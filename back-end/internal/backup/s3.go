package backup

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"tinycloud/backend/internal/config"
)

// S3Remote writes backups to an S3-compatible bucket using path-style URLs
// and AWS Signature Version 4. It supports AWS S3, Cloudflare R2, MinIO and
// other S3-compatible endpoints.
type S3Remote struct {
	endpoint    *url.URL
	bucket      string
	region      string
	accessKeyID string
	secretKey   string
	client      *http.Client
	now         func() time.Time
}

// NewS3Remote builds a remote store from the backup config. AWS S3 uses the
// regional endpoint when BACKUP_S3_ENDPOINT is empty; S3-compatible providers
// (R2, MinIO, ...) must set an http(s) endpoint.
func NewS3Remote(cfg config.BackupConfig, client *http.Client) (*S3Remote, error) {
	if strings.TrimSpace(cfg.S3Bucket) == "" {
		return nil, errors.New("BACKUP_S3_BUCKET is required")
	}
	region := strings.TrimSpace(cfg.S3Region)
	if region == "" {
		return nil, errors.New("BACKUP_S3_REGION must not be empty")
	}
	endpointRaw := strings.TrimSpace(cfg.S3Endpoint)
	if endpointRaw == "" {
		if strings.EqualFold(region, "auto") {
			return nil, errors.New("BACKUP_S3_ENDPOINT is required when BACKUP_S3_REGION=auto (Cloudflare R2, MinIO, ...)")
		}
		endpointRaw = "https://s3." + region + ".amazonaws.com"
	}
	endpoint, err := url.Parse(strings.TrimRight(endpointRaw, "/"))
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, fmt.Errorf("invalid BACKUP_S3_ENDPOINT %q", endpointRaw)
	}
	if cfg.S3AccessKeyID == "" || cfg.S3SecretKey == "" {
		return nil, errors.New("BACKUP_S3_ACCESS_KEY_ID and BACKUP_S3_SECRET_ACCESS_KEY are required")
	}
	if client == nil {
		client = &http.Client{Transport: http.DefaultTransport}
	}
	return &S3Remote{
		endpoint:    endpoint,
		bucket:      cfg.S3Bucket,
		region:      region,
		accessKeyID: cfg.S3AccessKeyID,
		secretKey:   cfg.S3SecretKey,
		client:      client,
		now:         time.Now,
	}, nil
}

func (s *S3Remote) Upload(ctx context.Context, key, filePath string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return fmt.Errorf("hash backup file: %w", err)
	}
	payloadHash := hex.EncodeToString(hash.Sum(nil))
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	request, err := s.newRequest(ctx, http.MethodPut, key, nil, payloadHash, file, info.Size())
	if err != nil {
		return err
	}
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return s3ResponseError(response)
	}
	return nil
}

func (s *S3Remote) List(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	token := ""
	for {
		query := url.Values{}
		query.Set("list-type", "2")
		query.Set("prefix", prefix)
		if token != "" {
			query.Set("continuation-token", token)
		}
		emptyHash := sha256.Sum256(nil)
		request, err := s.newRequest(ctx, http.MethodGet, "", query, hex.EncodeToString(emptyHash[:]), nil, 0)
		if err != nil {
			return nil, err
		}
		response, err := s.client.Do(request)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusOK {
			err := s3ResponseError(response)
			response.Body.Close()
			return nil, err
		}
		var result listBucketResult
		decodeErr := xml.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&result)
		response.Body.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("decode S3 list response: %w", decodeErr)
		}
		for _, object := range result.Contents {
			keys = append(keys, object.Key)
		}
		if !result.IsTruncated || result.NextContinuationToken == "" {
			break
		}
		token = result.NextContinuationToken
	}
	sort.Strings(keys)
	return keys, nil
}

func (s *S3Remote) Delete(ctx context.Context, key string) error {
	emptyHash := sha256.Sum256(nil)
	request, err := s.newRequest(ctx, http.MethodDelete, key, nil, hex.EncodeToString(emptyHash[:]), nil, 0)
	if err != nil {
		return err
	}
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || (response.StatusCode >= 200 && response.StatusCode < 300) {
		return nil
	}
	return s3ResponseError(response)
}

func (s *S3Remote) Download(ctx context.Context, key, destPath string) error {
	emptyHash := sha256.Sum256(nil)
	request, err := s.newRequest(ctx, http.MethodGet, key, nil, hex.EncodeToString(emptyHash[:]), nil, 0)
	if err != nil {
		return err
	}
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return s3ResponseError(response)
	}
	file, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(file, response.Body); err != nil {
		file.Close()
		os.Remove(destPath)
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		os.Remove(destPath)
		return err
	}
	return file.Close()
}

type listBucketResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	IsTruncated           bool     `xml:"IsTruncated"`
	NextContinuationToken string   `xml:"NextContinuationToken"`
	Contents              []struct {
		Key string `xml:"Key"`
	} `xml:"Contents"`
}

func (s *S3Remote) newRequest(ctx context.Context, method, key string, query url.Values, payloadHash string, body io.Reader, contentLength int64) (*http.Request, error) {
	rawPath := strings.TrimRight(s.endpoint.Path, "/")
	rawPath += "/" + encodeS3PathSegment(s.bucket)
	if key != "" {
		for _, segment := range strings.Split(strings.TrimLeft(key, "/"), "/") {
			rawPath += "/" + encodeS3PathSegment(segment)
		}
	}
	target := *s.endpoint
	target.Path = rawPath
	target.RawPath = rawPath
	target.RawQuery = ""
	if query != nil {
		target.RawQuery = canonicalQuery(query)
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.ContentLength = contentLength
	}
	request.Host = s.endpoint.Host

	now := s.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	request.Header.Set("X-Amz-Date", amzDate)
	request.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if body != nil {
		request.Header.Set("Content-Type", "application/octet-stream")
	}

	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", s.endpoint.Host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{
		method,
		rawPath,
		target.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	canonicalHash := sha256.Sum256([]byte(canonicalRequest))
	scope := dateStamp + "/" + s.region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(canonicalHash[:]),
	}, "\n")

	signingKey := hmacSHA256([]byte("AWS4"+s.secretKey), dateStamp)
	signingKey = hmacSHA256(signingKey, s.region)
	signingKey = hmacSHA256(signingKey, "s3")
	signingKey = hmacSHA256(signingKey, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
	request.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKeyID, scope, signedHeaders, signature,
	))
	return request, nil
}

func hmacSHA256(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(value))
	return mac.Sum(nil)
}

func encodeS3PathSegment(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func canonicalQuery(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	type pair struct{ key, value string }
	var pairs []pair
	for key, list := range values {
		if len(list) == 0 {
			pairs = append(pairs, pair{encodeS3PathSegment(key), ""})
			continue
		}
		for _, value := range list {
			pairs = append(pairs, pair{encodeS3PathSegment(key), encodeS3PathSegment(value)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].key == pairs[j].key {
			return pairs[i].value < pairs[j].value
		}
		return pairs[i].key < pairs[j].key
	})
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p.key+"="+p.value)
	}
	return strings.Join(parts, "&")
}

func s3ResponseError(response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	message := strings.TrimSpace(string(body))
	if message == "" {
		return fmt.Errorf("S3 request failed with HTTP %d", response.StatusCode)
	}
	return fmt.Errorf("S3 request failed with HTTP %d: %s", response.StatusCode, message)
}
