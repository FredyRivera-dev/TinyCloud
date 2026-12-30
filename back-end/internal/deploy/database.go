package deploy

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"tinycloud/backend/internal/dbstudio"
	"tinycloud/backend/internal/leader"
	"tinycloud/backend/internal/metrics"
)

const (
	databasePollInterval = 500 * time.Millisecond
	databaseJobTimeout   = 30 * time.Second
	databaseCleanupEvery = 10 * time.Minute
	databaseJobRetention = time.Hour
	// A normal SELECT is wrapped with LIMIT 1001 so a page never pulls an
	// entire table. Guard the output of everything else as well.
	databaseMaxOutputBytes = 8 << 20
)

// nullSentinel is how psql marks SQL NULL in CSV mode. The value is a rare
// Unicode control picture, so normal text is unlikely to collide with it.
const nullSentinel = "\u2400"

const psqlScript = `exec psql -X -v ON_ERROR_STOP=1 --csv -P null=` + nullSentinel + ` -U "${POSTGRES_USER:-postgres}" -d "${POSTGRES_DB:-postgres}" -f -`

// JSON jobs return one JSON value in a single column. Tuples-only unaligned
// output prints that value without a header row or CSV quoting, so the worker
// receives JSON instead of a CSV document whose first line is a column name.
const psqlJSONScript = `exec psql -X -v ON_ERROR_STOP=1 -t -A -P null=` + nullSentinel + ` -U "${POSTGRES_USER:-postgres}" -d "${POSTGRES_DB:-postgres}" -f -`

const psqlOptions = `-c statement_timeout=15000 -c lock_timeout=5000 -c idle_in_transaction_session_timeout=20000`

type DatabaseWorkerConfig struct {
	DeployerID     string
	LeaseTTL       time.Duration
	HeartbeatEvery time.Duration
	PollInterval   time.Duration
	Metrics        *metrics.Metrics
}

// DatabaseWorker consumes database_jobs and runs them with psql inside the
// project's Postgres container. It runs beside the deployment pipeline, so a
// long build never delays a query and a query never blocks a deploy.
type DatabaseWorker struct {
	store  *dbstudio.Store
	docker *Docker
	cfg    DatabaseWorkerConfig
	logger *slog.Logger
}

func NewDatabaseWorker(store *dbstudio.Store, cfg DatabaseWorkerConfig, logger *slog.Logger) *DatabaseWorker {
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 2 * time.Minute
	}
	if cfg.HeartbeatEvery <= 0 {
		cfg.HeartbeatEvery = 20 * time.Second
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = databasePollInterval
	}
	if cfg.PollInterval > 2*time.Second {
		cfg.PollInterval = 2 * time.Second
	}
	return &DatabaseWorker{
		store:  store,
		docker: &Docker{Runner: ExecRunner{Env: dockerEnv()}},
		cfg:    cfg,
		logger: logger,
	}
}

func (w *DatabaseWorker) Run(ctx context.Context) {
	stop := w.cfg.Metrics.DeployerLoopStarted("database")
	defer stop()
	go func() {
		stopCleanup := w.cfg.Metrics.DeployerLoopStarted("database_cleanup")
		defer stopCleanup()
		w.cleanupLoop(ctx)
	}()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		job, err := w.store.Lease(ctx, w.cfg.DeployerID, w.cfg.LeaseTTL)
		if err != nil {
			if !errors.Is(err, dbstudio.ErrNotFound) {
				w.logger.Error("lease database job failed", "error", err)
			}
			if !sleep(ctx, w.cfg.PollInterval) {
				return
			}
			continue
		}
		w.runJob(ctx, job)
	}
}

func (w *DatabaseWorker) cleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(databaseCleanupEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			leader.RunOnce(ctx, w.store.Pool(), leader.KeyDatabaseJobCleanup, w.logger, func(ctx context.Context) {
				if err := w.store.Cleanup(ctx, databaseJobRetention); err != nil {
					w.logger.Warn("clean database jobs failed", "error", err)
				}
			})
		}
	}
}

func (w *DatabaseWorker) runJob(ctx context.Context, job dbstudio.Job) {
	log := w.logger.With("database_job_id", job.ID, "project_id", job.ProjectID,
		"service", job.Service, "kind", job.Kind)

	runCtx, cancel := context.WithTimeout(ctx, databaseJobTimeout)
	defer cancel()

	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(w.cfg.HeartbeatEvery)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if err := w.store.Heartbeat(runCtx, job.ID, w.cfg.DeployerID, w.cfg.LeaseTTL); err != nil {
					log.Warn("database job lease lost", "error", err)
					cancel()
					return
				}
			}
		}
	}()

	started := time.Now()
	result, err := w.execute(runCtx, job)
	cancel()
	<-heartbeatDone

	finalCtx, finalCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer finalCancel()
	if err != nil {
		log.Warn("database job failed", "error", err)
		if failErr := w.store.Fail(finalCtx, job.ID, w.cfg.DeployerID, cleanDatabaseError(err)); failErr != nil {
			log.Warn("could not record database job failure", "error", failErr)
		}
		return
	}
	duration := time.Since(started).Milliseconds()
	if err := w.store.Complete(finalCtx, job.ID, w.cfg.DeployerID, result, int(duration)); err != nil {
		log.Warn("could not record database job result", "error", err)
		return
	}
	log.Info("database job finished", "duration_ms", duration)
}

func (w *DatabaseWorker) execute(ctx context.Context, job dbstudio.Job) ([]byte, error) {
	container, err := w.docker.FindProjectService(ctx, job.ProjectID, job.Service)
	if err != nil {
		return nil, err
	}

	statement := job.Statement()
	if job.Kind == "json" {
		output, err := w.exec(ctx, container.ID, statement, psqlJSONScript)
		if err != nil {
			return nil, err
		}
		return parseJSONOutput(output)
	}

	return w.runUserSQL(ctx, container.ID, statement)
}

// parseJSONOutput extracts the single JSON value a json job returned. The
// tuples-only psql mode emits it bare; the CSV fallback keeps older captured
// output (header row plus one quoted field) readable instead of masking a
// schema or rows payload as an opaque failure.
func parseJSONOutput(output []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(output)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("the database returned an unexpected response")
	}
	if string(trimmed) == nullSentinel {
		return []byte("null"), nil
	}
	if json.Valid(trimmed) {
		return trimmed, nil
	}
	reader := csv.NewReader(bytes.NewReader(trimmed))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err == nil && len(records) == 2 && len(records[1]) == 1 {
		value := bytes.TrimSpace([]byte(records[1][0]))
		if json.Valid(value) {
			return value, nil
		}
	}
	return nil, fmt.Errorf("the database returned an unexpected response")
}

func (w *DatabaseWorker) exec(ctx context.Context, containerID, statement, script string) ([]byte, error) {
	output, err := w.docker.RunInput(ctx, []byte(statement), "docker", "exec", "-i",
		"-e", "PGOPTIONS="+psqlOptions,
		containerID, "sh", "-c", script)
	if err != nil {
		return nil, err
	}
	if len(output) > databaseMaxOutputBytes {
		output = output[:databaseMaxOutputBytes]
	}
	return output, nil
}

type queryResult struct {
	Columns    []string    `json:"columns"`
	Rows       [][]*string `json:"rows"`
	RowCount   int         `json:"row_count"`
	Command    string      `json:"command,omitempty"`
	Truncated  bool        `json:"truncated"`
	DurationMS int         `json:"duration_ms,omitempty"`
}

func (w *DatabaseWorker) runUserSQL(ctx context.Context, containerID, statement string) ([]byte, error) {
	statement = trimTrailingSemicolons(strings.TrimSpace(statement))
	keyword, statements := scanSQL(statement)
	if statements == 0 || keyword == "" {
		return nil, fmt.Errorf("enter a SQL statement")
	}
	if statements > 1 {
		return nil, fmt.Errorf("run one statement at a time")
	}

	resultProducing := isResultStatement(keyword)
	prepared := statement
	if strings.EqualFold(keyword, "select") || strings.EqualFold(keyword, "values") || strings.EqualFold(keyword, "table") {
		prepared = "SELECT * FROM (" + statement + ") AS __tinycloud_query LIMIT 1001"
	}

	started := time.Now()
	output, err := w.exec(ctx, containerID, prepared, psqlScript)
	if err != nil {
		return nil, err
	}
	result, err := parseQueryOutput(output, resultProducing)
	if err != nil {
		return nil, err
	}
	result.DurationMS = int(time.Since(started).Milliseconds())
	return json.Marshal(result)
}

// parseQueryOutput turns psql CSV output into columns, rows and an optional
// command tag. Rows keep NULL separate from the empty string.
func parseQueryOutput(output []byte, resultProducing bool) (queryResult, error) {
	text := strings.TrimSpace(string(output))
	result := queryResult{Columns: []string{}, Rows: [][]*string{}}
	if text == "" {
		return result, nil
	}

	body, command := splitCommandTags(text, resultProducing)
	result.Command = command
	if strings.TrimSpace(body) == "" {
		return result, nil
	}

	reader := csv.NewReader(strings.NewReader(body))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return queryResult{}, fmt.Errorf("could not read the query result")
	}
	if len(records) == 0 {
		return result, nil
	}
	result.Columns = records[0]
	rows := make([][]*string, 0, len(records)-1)
	for _, record := range records[1:] {
		row := make([]*string, len(result.Columns))
		for i := range result.Columns {
			if i >= len(record) {
				continue
			}
			value := record[i]
			if value == nullSentinel {
				continue
			}
			row[i] = &value
		}
		rows = append(rows, row)
	}
	if len(rows) > 1000 {
		rows = rows[:1000]
		result.Truncated = true
	}
	result.Rows = rows
	result.RowCount = len(rows)
	return result, nil
}

var commandTagPattern = regexp.MustCompile(`^(INSERT \d+ \d+|UPDATE \d+|DELETE \d+|MERGE \d+|SELECT \d+|MOVE \d+|FETCH \d+|COPY \d+|CREATE [A-Z ]+|ALTER [A-Z ]+|DROP [A-Z ]+|TRUNCATE TABLE|BEGIN|COMMIT|ROLLBACK|SET|RESET|SHOW|DO|CALL|VACUUM|ANALYZE|GRANT|REVOKE|COMMENT|REINDEX|CLUSTER|DISCARD|LISTEN|NOTIFY|UNLISTEN|PREPARE|EXECUTE|DEALLOCATE|LOCK TABLE [A-Za-z0-9_." ]+|CHECKPOINT|IMPORT FOREIGN SCHEMA|REFRESH MATERIALIZED VIEW|SECURITY LABEL|CLOSE CURSOR)$`)

// splitCommandTags removes the psql command tags that follow DML or DDL.
// Result-producing statements never emit them, so their CSV body is kept
// intact even when a value looks like a tag.
func splitCommandTags(text string, resultProducing bool) (string, string) {
	if resultProducing {
		return text, ""
	}
	lines := strings.Split(text, "\n")
	end := len(lines)
	command := ""
	for end > 0 {
		line := strings.TrimSpace(lines[end-1])
		if line == "" {
			end--
			continue
		}
		if !commandTagPattern.MatchString(line) {
			break
		}
		if command == "" {
			command = line
		}
		end--
	}
	return strings.Join(lines[:end], "\n"), command
}

func isResultStatement(keyword string) bool {
	switch strings.ToLower(keyword) {
	case "select", "values", "table", "with", "show", "explain", "execute":
		return true
	}
	return false
}

func trimTrailingSemicolons(statement string) string {
	for {
		statement = strings.TrimSpace(statement)
		if !strings.HasSuffix(statement, ";") {
			return statement
		}
		statement = statement[:len(statement)-1]
	}
}

func cleanDatabaseError(err error) string {
	message := strings.TrimSpace(err.Error())
	message = strings.TrimPrefix(message, "docker failed: ")
	message = strings.TrimPrefix(message, "docker exec failed: ")
	message = regexp.MustCompile(`^psql:<stdin>:\d+: `).ReplaceAllString(message, "")
	return message
}

// scanSQL returns the first keyword and the number of top-level statements.
// It understands comments, quoted strings, identifiers and dollar-quoted
// bodies, so semicolons inside a function do not count as separators.
func scanSQL(input string) (string, int) {
	first := ""
	statements := 0
	i := 0
	for i < len(input) {
		i = skipSpaceAndComments(input, i)
		if i >= len(input) {
			break
		}
		if input[i] == ';' {
			i++
			continue
		}
		statements++
		if first == "" {
			first = readKeyword(input[i:])
		}
		i = skipStatement(input, i)
	}
	return first, statements
}

func readKeyword(input string) string {
	end := 0
	for end < len(input) {
		c := input[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			end++
			continue
		}
		break
	}
	return strings.ToLower(input[:end])
}

func skipSpaceAndComments(input string, i int) int {
	for i < len(input) {
		c := input[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if strings.HasPrefix(input[i:], "--") {
			if newline := strings.IndexByte(input[i:], '\n'); newline >= 0 {
				i += newline + 1
			} else {
				return len(input)
			}
			continue
		}
		if strings.HasPrefix(input[i:], "/*") {
			i = skipBlockComment(input, i)
			continue
		}
		return i
	}
	return i
}

func skipStatement(input string, i int) int {
	for i < len(input) {
		switch {
		case input[i] == ';':
			return i + 1
		case input[i] == '\'':
			i = skipSingleQuoted(input, i)
		case input[i] == '"':
			i = skipDoubleQuoted(input, i)
		case input[i] == '$':
			if end, ok := dollarTag(input, i); ok {
				i = skipDollarQuoted(input, i, end)
			} else {
				i++
			}
		case strings.HasPrefix(input[i:], "--"):
			if newline := strings.IndexByte(input[i:], '\n'); newline >= 0 {
				i += newline + 1
			} else {
				return len(input)
			}
		case strings.HasPrefix(input[i:], "/*"):
			i = skipBlockComment(input, i)
		default:
			i++
		}
	}
	return i
}

func skipSingleQuoted(input string, i int) int {
	escapes := i > 0 && (input[i-1] == 'E' || input[i-1] == 'e') &&
		(i < 2 || !isIdentifierByte(input[i-2]))
	i++
	for i < len(input) {
		if escapes && input[i] == '\\' {
			i += 2
			continue
		}
		if input[i] == '\'' {
			if i+1 < len(input) && input[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return i
}

func skipDoubleQuoted(input string, i int) int {
	i++
	for i < len(input) {
		if input[i] == '"' {
			if i+1 < len(input) && input[i+1] == '"' {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return i
}

func skipBlockComment(input string, i int) int {
	depth := 1
	i += 2
	for i < len(input) && depth > 0 {
		switch {
		case strings.HasPrefix(input[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(input[i:], "*/"):
			depth--
			i += 2
		default:
			i++
		}
	}
	return i
}

// dollarTag returns the end of a $tag$ opener at i.
func dollarTag(input string, i int) (int, bool) {
	if i > 0 && isIdentifierByte(input[i-1]) {
		return 0, false
	}
	end := i + 1
	if end < len(input) && input[end] == '$' {
		return end + 1, true
	}
	if end >= len(input) || !isIdentifierStart(input[end]) {
		return 0, false
	}
	for end < len(input) && isIdentifierByte(input[end]) {
		end++
	}
	if end >= len(input) || input[end] != '$' {
		return 0, false
	}
	return end + 1, true
}

func skipDollarQuoted(input string, start, openerEnd int) int {
	tag := input[start:openerEnd]
	if closeIndex := strings.Index(input[openerEnd:], tag); closeIndex >= 0 {
		return openerEnd + closeIndex + len(tag)
	}
	return len(input)
}

func isIdentifierStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentifierByte(c byte) bool {
	return isIdentifierStart(c) || (c >= '0' && c <= '9')
}
