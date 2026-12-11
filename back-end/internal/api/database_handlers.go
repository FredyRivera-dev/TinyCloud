package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"tinycloud/backend/internal/dbstudio"
	"tinycloud/backend/internal/deployments"
	"tinycloud/backend/internal/projects"
	"tinycloud/backend/internal/users"
)

const (
	databaseJobWait      = 8 * time.Second
	databaseJobPoll      = 120 * time.Millisecond
	databaseMaxSQL       = 100_000
	databaseMaxQueryName = 80
)

var (
	errDatabaseUnavailable = errors.New("this project does not have a Postgres database")
	errDatabasePaused      = errors.New("the project is paused")
)

// databaseInfo reports whether the project has a Postgres service and how to
// render the sidebar. It never fails the overview when the deployment config
// is missing or malformed: the module simply stays hidden.
func (s *Server) databaseInfo(ctx context.Context, project projects.Project, user *users.User) dbstudio.Info {
	paused := project.RuntimeState == projects.RuntimePaused
	info := dbstudio.Info{
		Paused:   paused,
		CanWrite: canWriteDatabase(project, user),
		Services: []dbstudio.Service{},
	}
	if paused {
		return info
	}
	deployment, err := s.deployments.CurrentForProject(ctx, project.ID)
	if err != nil {
		if !errors.Is(err, deployments.ErrNotFound) {
			s.logger.Warn("database info: current deployment failed", "error", err, "project_id", project.ID)
		}
		return info
	}
	states := map[string]dbstudio.ContainerState{}
	if instances, err := s.deployments.LatestProjectContainers(ctx, project.ID); err == nil {
		for _, instance := range instances {
			if instance.Service == "" {
				continue
			}
			current := states[instance.Service]
			current.State = instance.Status
			current.Running = current.Running || instance.Status == "running"
			states[instance.Service] = current
		}
	}
	return dbstudio.InfoFromConfig(deployment.ConfigJSON, paused, canWriteDatabase(project, user), states)
}

func canWriteDatabase(project projects.Project, user *users.User) bool {
	if user != nil && user.Role == "admin" {
		return true
	}
	return project.MyRole != nil && *project.MyRole == "owner"
}

func (s *Server) handleProjectDatabase(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.databaseInfo(r.Context(), project, user))
}

// resolveDatabaseService returns the requested Postgres service, defaulting
// to the first one declared by the deployment.
func (s *Server) resolveDatabaseService(ctx context.Context, project projects.Project, requested string) (string, error) {
	if project.RuntimeState == projects.RuntimePaused {
		return "", errDatabasePaused
	}
	deployment, err := s.deployments.CurrentForProject(ctx, project.ID)
	if errors.Is(err, deployments.ErrNotFound) {
		return "", errDatabaseUnavailable
	}
	if err != nil {
		return "", err
	}
	names := dbstudio.PostgresServices(deployment.ConfigJSON)
	if len(names) == 0 {
		return "", errDatabaseUnavailable
	}
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return names[0], nil
	}
	for _, name := range names {
		if name == requested {
			return requested, nil
		}
	}
	return "", errDatabaseUnavailable
}

// databaseJob enqueues a job and waits a short while for the deployer. The
// response is always a job: queued and running jobs are polled by the client.
func (s *Server) databaseJob(ctx context.Context, projectID, userID, service, kind, sql string) (dbstudio.Job, error) {
	job, err := s.dbJobs.Enqueue(ctx, dbstudio.EnqueueParams{
		ProjectID:   projectID,
		Service:     service,
		Kind:        kind,
		SQL:         sql,
		RequestedBy: &userID,
	})
	if err != nil {
		return dbstudio.Job{}, err
	}
	deadline := time.Now().Add(databaseJobWait)
	for {
		current, err := s.dbJobs.Get(ctx, projectID, job.ID)
		if err != nil {
			return dbstudio.Job{}, err
		}
		if current.Status == dbstudio.JobSucceeded || current.Status == dbstudio.JobFailed {
			return current, nil
		}
		if time.Now().After(deadline) {
			return current, nil
		}
		select {
		case <-ctx.Done():
			return dbstudio.Job{}, ctx.Err()
		case <-time.After(databaseJobPoll):
		}
	}
}

func (s *Server) writeDatabaseJob(w http.ResponseWriter, job dbstudio.Job, err error) {
	if err != nil {
		s.writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) writeDatabaseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errDatabaseUnavailable):
		writeError(w, http.StatusConflict, "database_unavailable", "This project does not have a Postgres database.")
	case errors.Is(err, errDatabasePaused):
		writeError(w, http.StatusConflict, "project_paused", "This project is paused. Resume it to use the database.")
	case errors.Is(err, dbstudio.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Database job not found")
	default:
		s.logger.Error("database request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
	}
}

func (s *Server) handleDatabaseSchema(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	service, err := s.resolveDatabaseService(r.Context(), project, r.URL.Query().Get("service"))
	if err != nil {
		s.writeDatabaseError(w, err)
		return
	}
	job, err := s.databaseJob(r.Context(), project.ID, user.ID, service, "json", dbstudio.SchemaSQL())
	s.writeDatabaseJob(w, job, err)
}

type databaseQueryRequest struct {
	Service string `json:"service"`
	SQL     string `json:"sql"`
}

func (s *Server) handleDatabaseQuery(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canWriteDatabase(project, user) {
		writeError(w, http.StatusForbidden, "forbidden", "Only project owners can run queries.")
		return
	}
	var body databaseQueryRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	body.SQL = strings.TrimSpace(body.SQL)
	if body.SQL == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "Write a SQL statement first.")
		return
	}
	if len(body.SQL) > databaseMaxSQL {
		writeError(w, http.StatusBadRequest, "bad_request", "The statement is too large.")
		return
	}
	service, err := s.resolveDatabaseService(r.Context(), project, body.Service)
	if err != nil {
		s.writeDatabaseError(w, err)
		return
	}
	job, err := s.databaseJob(r.Context(), project.ID, user.ID, service, "sql", body.SQL)
	s.writeDatabaseJob(w, job, err)
}

func (s *Server) handleDatabaseJob(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	id, ok := pathUUID(w, r, "jobId")
	if !ok {
		return
	}
	job, err := s.dbJobs.Get(r.Context(), project.ID, id)
	if err != nil {
		s.writeDatabaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDatabaseRows(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	limit, err := parseQueryInt(r, "limit", 100, 1, 500)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	offset, err := parseQueryInt(r, "offset", 0, 0, 1_000_000)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	query, err := dbstudio.RowsSQL(
		r.PathValue("schema"), r.PathValue("table"),
		r.URL.Query().Get("order"), r.URL.Query().Get("direction"),
		r.URL.Query().Get("column"), r.URL.Query().Get("value"),
		limit, offset,
	)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	service, err := s.resolveDatabaseService(r.Context(), project, r.URL.Query().Get("service"))
	if err != nil {
		s.writeDatabaseError(w, err)
		return
	}
	job, err := s.databaseJob(r.Context(), project.ID, user.ID, service, "json", query)
	s.writeDatabaseJob(w, job, err)
}

type databaseRowRequest struct {
	Service string         `json:"service"`
	Values  map[string]any `json:"values"`
	Where   map[string]any `json:"where"`
}

func (s *Server) handleDatabaseInsertRow(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canWriteDatabase(project, user) {
		writeError(w, http.StatusForbidden, "forbidden", "Only project owners can edit rows.")
		return
	}
	var body databaseRowRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	query, err := dbstudio.InsertSQL(r.PathValue("schema"), r.PathValue("table"), body.Values)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.runRowMutation(w, r, project, user, body.Service, query)
}

func (s *Server) handleDatabaseUpdateRow(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canWriteDatabase(project, user) {
		writeError(w, http.StatusForbidden, "forbidden", "Only project owners can edit rows.")
		return
	}
	var body databaseRowRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	query, err := dbstudio.UpdateSQL(r.PathValue("schema"), r.PathValue("table"), body.Values, body.Where)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.runRowMutation(w, r, project, user, body.Service, query)
}

func (s *Server) handleDatabaseDeleteRow(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	if !canWriteDatabase(project, user) {
		writeError(w, http.StatusForbidden, "forbidden", "Only project owners can edit rows.")
		return
	}
	var body databaseRowRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	query, err := dbstudio.DeleteSQL(r.PathValue("schema"), r.PathValue("table"), body.Where)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.runRowMutation(w, r, project, user, body.Service, query)
}

func (s *Server) runRowMutation(w http.ResponseWriter, r *http.Request, project projects.Project, user *users.User, service, query string) {
	resolved, err := s.resolveDatabaseService(r.Context(), project, service)
	if err != nil {
		s.writeDatabaseError(w, err)
		return
	}
	job, err := s.databaseJob(r.Context(), project.ID, user.ID, resolved, "json", query)
	s.writeDatabaseJob(w, job, err)
}

// --- Saved queries ---

type savedQueryRequest struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
}

func (s *Server) handleListSavedQueries(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	queries, err := s.dbJobs.ListSavedQueries(r.Context(), project.ID, user.ID)
	if err != nil {
		s.logger.Error("list saved queries failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, queries)
}

func (s *Server) handleCreateSavedQuery(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	body, ok := decodeSavedQuery(w, r)
	if !ok {
		return
	}
	query, err := s.dbJobs.CreateSavedQuery(r.Context(), project.ID, user.ID, body.Name, body.SQL)
	if err != nil {
		s.logger.Error("create saved query failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusCreated, query)
}

func (s *Server) handleUpdateSavedQuery(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	id, ok := pathUUID(w, r, "queryId")
	if !ok {
		return
	}
	body, ok := decodeSavedQuery(w, r)
	if !ok {
		return
	}
	query, err := s.dbJobs.UpdateSavedQuery(r.Context(), project.ID, user.ID, id, body.Name, body.SQL)
	if errors.Is(err, dbstudio.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "Saved query not found")
		return
	}
	if err != nil {
		s.logger.Error("update saved query failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, query)
}

func (s *Server) handleDeleteSavedQuery(w http.ResponseWriter, r *http.Request) {
	project, user, ok := s.loadProjectAccess(w, r)
	if !ok {
		return
	}
	id, ok := pathUUID(w, r, "queryId")
	if !ok {
		return
	}
	err := s.dbJobs.DeleteSavedQuery(r.Context(), project.ID, user.ID, id)
	if errors.Is(err, dbstudio.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "Saved query not found")
		return
	}
	if err != nil {
		s.logger.Error("delete saved query failed", "error", err, "project_id", project.ID)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeSavedQuery(w http.ResponseWriter, r *http.Request) (savedQueryRequest, bool) {
	var body savedQueryRequest
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return savedQueryRequest{}, false
	}
	body.Name = strings.TrimSpace(body.Name)
	body.SQL = strings.TrimSpace(body.SQL)
	if body.Name == "" || len(body.Name) > databaseMaxQueryName {
		writeError(w, http.StatusBadRequest, "bad_request", "The name must be between 1 and 80 characters.")
		return savedQueryRequest{}, false
	}
	if body.SQL == "" || len(body.SQL) > databaseMaxSQL {
		writeError(w, http.StatusBadRequest, "bad_request", "The statement is too large.")
		return savedQueryRequest{}, false
	}
	return body, true
}
