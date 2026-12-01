package agent

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/llmhttp"
	"github.com/Autumn-27/norma/llm"
	"github.com/golang-jwt/jwt/v5"
)

// FormatVertex selects Google Cloud Vertex AI's Gemini generateContent REST API
// (POST /{version}/projects/{project}/locations/{location}/publishers/google/models/{model}:...).
const FormatVertex llm.Format = "vertex"

const (
	defaultVertexLocation = "global"
	defaultGoogleTokenURL = "https://oauth2.googleapis.com/token"
	vertexCloudScope      = "https://www.googleapis.com/auth/cloud-platform"
)

// NormalizeVertexBaseURL strips a pasted Vertex AI endpoint suffix
// (/projects/..., /publishers/..., or /models/...) back to the API base URL.
func NormalizeVertexBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.Index(s, "/projects/"); idx >= 0 {
		s = s[:idx]
	} else if idx := strings.Index(s, "/publishers/"); idx >= 0 {
		s = s[:idx]
	} else {
		s = NormalizeGeminiBaseURL(s)
	}
	return strings.TrimRight(s, "/")
}

// VertexBaseWithVersion normalizes raw, applies the official Vertex AI
// regional/global endpoint when empty, and appends "/v1" when the URL has no
// explicit API version segment.
func VertexBaseWithVersion(raw, location string) string {
	base := NormalizeVertexBaseURL(raw)
	if base == "" {
		loc := strings.TrimSpace(location)
		if loc == "" || strings.EqualFold(loc, defaultVertexLocation) {
			return "https://aiplatform.googleapis.com/v1"
		}
		return "https://" + loc + "-aiplatform.googleapis.com/v1"
	}
	if hasGeminiAPIVersion(base) {
		return base
	}
	return base + "/v1"
}

// VertexEndpointURL builds the Vertex AI generateContent / streamGenerateContent URL.
func VertexEndpointURL(baseURL, project, location, model string, stream bool) string {
	loc := strings.TrimSpace(location)
	if loc == "" {
		loc = defaultVertexLocation
	}
	base := VertexBaseWithVersion(baseURL, loc)
	m := strings.TrimPrefix(strings.TrimSpace(model), "models/")
	if m == "" {
		m = defaultGeminiModel
	}
	u := base + "/projects/" + url.PathEscape(strings.TrimSpace(project)) +
		"/locations/" + url.PathEscape(loc) +
		"/publishers/google/models/" + url.PathEscape(m)
	if stream {
		return u + ":streamGenerateContent?alt=sse"
	}
	return u + ":generateContent"
}

// VertexModelsURL builds the Vertex AI Google publisher models list URL.
func VertexModelsURL(baseURL, location string) string {
	loc := strings.TrimSpace(location)
	if loc == "" {
		loc = defaultVertexLocation
	}
	base := VertexBaseWithVersion(baseURL, loc)
	// Publisher model listing on Vertex AI is served on v1beta1.
	if strings.HasSuffix(base, "/v1") {
		base = strings.TrimSuffix(base, "/v1") + "/v1beta1"
	}
	return base + "/publishers/google/models?pageSize=100"
}

// VertexOpenAIBaseURL builds the base URL for Vertex AI's OpenAI-compatible
// MaaS endpoint (to which norma appends /chat/completions).
func VertexOpenAIBaseURL(baseURL, project, location string) string {
	loc := strings.TrimSpace(location)
	if loc == "" {
		loc = defaultVertexLocation
	}
	base := VertexBaseWithVersion(baseURL, loc)
	return base + "/projects/" + url.PathEscape(strings.TrimSpace(project)) +
		"/locations/" + url.PathEscape(loc) +
		"/endpoints/openapi"
}

func isVertexGeminiModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	m = strings.TrimPrefix(m, "publishers/google/models/")
	m = strings.TrimPrefix(m, "models/")
	return m == "" || strings.HasPrefix(m, "gemini-")
}

func normalizeVertexOpenAIModel(model string) string {
	m := strings.TrimSpace(model)
	if m == "" || strings.Contains(m, "/") {
		return m
	}
	lower := strings.ToLower(m)
	switch {
	case strings.HasPrefix(lower, "deepseek-"):
		return "deepseek-ai/" + m
	case strings.HasPrefix(lower, "llama-"):
		return "meta/" + m
	case strings.HasPrefix(lower, "qwen"):
		return "qwen/" + m
	case strings.HasPrefix(lower, "mistral-"), strings.HasPrefix(lower, "codestral-"):
		return "mistralai/" + m
	case strings.HasPrefix(lower, "glm-"):
		return "zai-org/" + m
	case strings.HasPrefix(lower, "gpt-oss-"):
		return "openai/" + m
	}
	return m
}

func newVertexOpenAIProvider(c Config, client *http.Client) (llm.Provider, error) {
	loc := strings.TrimSpace(c.VertexLocation)
	if loc == "" {
		loc = defaultVertexLocation
	}
	tokenClient, err := llmhttp.NewClient(c.Proxy)
	if err != nil {
		return nil, err
	}
	tokenClient.Timeout = 30 * time.Second
	ts, err := newVertexTokenSource(c, tokenClient)
	if err != nil {
		return nil, err
	}
	project := strings.TrimSpace(c.VertexProject)
	if project == "" {
		project = strings.TrimSpace(ts.creds.ProjectID)
	}
	if project == "" {
		project = strings.TrimSpace(ts.creds.QuotaProject)
	}
	if project == "" {
		return nil, fmt.Errorf("vertex: GCP project is required")
	}

	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = &vertexAuthTransport{base: base, ts: ts}

	lc := llm.Config{
		Format:                llm.FormatOpenAI,
		BaseURL:               VertexOpenAIBaseURL(c.BaseURL, project, loc),
		Model:                 normalizeVertexOpenAIModel(c.Model),
		HTTPClient:            client,
		ThinkingType:          c.ThinkingType,
		ReasoningEffort:       c.ReasoningEffort,
		MaxTokensField:        c.MaxTokensField,
		MaxRetries:            c.Retry.ConnectAttempts,
		RetryInterval:         c.Retry.ConnectInterval,
		EmptyResponseRetries:  c.Retry.EmptyAttempts,
		EmptyResponseInterval: c.Retry.EmptyInterval,
	}
	return llm.NewProvider(lc)
}

type vertexAuthTransport struct {
	base http.RoundTripper
	ts   *vertexTokenSource
}

func (t *vertexAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tok, err := t.ts.token(req.Context())
	if err != nil {
		return nil, err
	}
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "Bearer "+tok)
	resp, err := t.base.RoundTrip(r)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || req.GetBody == nil {
		return resp, err
	}
	resp.Body.Close()
	t.ts.invalidate()
	tok, err = t.ts.token(req.Context())
	if err != nil {
		return nil, err
	}
	r2 := req.Clone(req.Context())
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	r2.Body = body
	r2.Header.Set("Authorization", "Bearer "+tok)
	return t.base.RoundTrip(r2)
}

// VertexAccessToken resolves an OAuth2 Bearer token for the given Vertex AI config.
func VertexAccessToken(ctx context.Context, cfg Config) (string, error) {
	httpClient, err := llmhttp.NewClient(cfg.Proxy)
	if err != nil {
		return "", err
	}
	httpClient.Timeout = 30 * time.Second
	ts, err := newVertexTokenSource(cfg, httpClient)
	if err != nil {
		return "", err
	}
	return ts.token(ctx)
}

type vertexCreds struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	QuotaProject string `json:"quota_project_id"`
	// service_account fields
	PrivateKey  string `json:"private_key"`
	ClientEmail string `json:"client_email"`
	TokenURI    string `json:"token_uri"`
	// authorized_user (ADC) fields
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
}

type vertexTokenSource struct {
	creds      vertexCreds
	privateKey *rsa.PrivateKey
	tokenURL   string
	httpClient *http.Client

	mu          sync.Mutex
	accessToken string
	expiresAt   time.Time
}

func newVertexTokenSource(cfg Config, httpClient *http.Client) (*vertexTokenSource, error) {
	raw, err := loadVertexCredsBytes(cfg)
	if err != nil {
		return nil, err
	}
	var creds vertexCreds
	if err := json.Unmarshal(raw, &creds); err != nil {
		return nil, fmt.Errorf("vertex: parse credentials JSON: %w", err)
	}
	ts := &vertexTokenSource{
		creds:      creds,
		tokenURL:   strings.TrimSpace(creds.TokenURI),
		httpClient: httpClient,
	}
	if ts.tokenURL == "" {
		ts.tokenURL = defaultGoogleTokenURL
	}
	switch creds.Type {
	case "service_account":
		if creds.ClientEmail == "" || creds.PrivateKey == "" {
			return nil, fmt.Errorf("vertex: service_account JSON missing client_email or private_key")
		}
		pk, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(creds.PrivateKey))
		if err != nil {
			return nil, fmt.Errorf("vertex: parse service_account private_key: %w", err)
		}
		ts.privateKey = pk
	case "authorized_user":
		if creds.ClientID == "" || creds.ClientSecret == "" || creds.RefreshToken == "" {
			return nil, fmt.Errorf("vertex: ADC JSON missing client_id, client_secret, or refresh_token")
		}
	default:
		return nil, fmt.Errorf("vertex: unsupported credentials type %q (expected service_account or authorized_user)", creds.Type)
	}
	return ts, nil
}

func loadVertexCredsBytes(cfg Config) ([]byte, error) {
	mode := strings.TrimSpace(cfg.VertexAuthMode)
	secret := strings.TrimSpace(cfg.APIKey)

	// Option 2: service-account.json (pasted JSON or file path).
	if mode == "service_account" || (mode == "" && secret != "") {
		if secret == "" {
			return nil, fmt.Errorf("vertex: service_account mode requires service-account.json path or JSON content")
		}
		if strings.HasPrefix(secret, "{") {
			return []byte(secret), nil
		}
		data, err := os.ReadFile(secret)
		if err != nil {
			return nil, fmt.Errorf("vertex: read service-account file %q: %w", secret, err)
		}
		return data, nil
	}

	// Option 1: gcloud auth application-default login (ADC).
	path := strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"))
	if path == "" {
		var err error
		path, err = defaultADCPath()
		if err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("vertex: read ADC credentials %q (run `gcloud auth application-default login`): %w", path, err)
	}
	return data, nil
}

func defaultADCPath() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("CLOUDSDK_CONFIG")); dir != "" {
		return filepath.Join(dir, "application_default_credentials.json"), nil
	}
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			return filepath.Join(appData, "gcloud", "application_default_credentials.json"), nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("vertex: resolve home directory for ADC: %w", err)
	}
	return filepath.Join(home, ".config", "gcloud", "application_default_credentials.json"), nil
}

func (ts *vertexTokenSource) invalidate() {
	ts.mu.Lock()
	ts.accessToken = ""
	ts.expiresAt = time.Time{}
	ts.mu.Unlock()
}

func (ts *vertexTokenSource) token(ctx context.Context) (string, error) {
	ts.mu.Lock()
	if ts.accessToken != "" && time.Now().Add(60*time.Second).Before(ts.expiresAt) {
		tok := ts.accessToken
		ts.mu.Unlock()
		return tok, nil
	}
	ts.mu.Unlock()

	tok, exp, err := ts.fetchToken(ctx)
	if err != nil {
		return "", err
	}

	ts.mu.Lock()
	ts.accessToken = tok
	ts.expiresAt = exp
	ts.mu.Unlock()
	return tok, nil
}

func (ts *vertexTokenSource) fetchToken(ctx context.Context) (string, time.Time, error) {
	form := url.Values{}
	switch ts.creds.Type {
	case "service_account":
		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss":   ts.creds.ClientEmail,
			"sub":   ts.creds.ClientEmail,
			"aud":   ts.tokenURL,
			"scope": vertexCloudScope,
			"iat":   now.Unix(),
			"exp":   now.Add(time.Hour).Unix(),
		})
		assertion, err := tok.SignedString(ts.privateKey)
		if err != nil {
			return "", time.Time{}, fmt.Errorf("vertex: sign JWT: %w", err)
		}
		form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
		form.Set("assertion", assertion)
	case "authorized_user":
		form.Set("grant_type", "refresh_token")
		form.Set("client_id", ts.creds.ClientID)
		form.Set("client_secret", ts.creds.ClientSecret)
		form.Set("refresh_token", ts.creds.RefreshToken)
	default:
		return "", time.Time{}, fmt.Errorf("vertex: unsupported credentials type %q", ts.creds.Type)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := ts.httpClient.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("vertex: token request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("vertex: read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, fmt.Errorf("vertex: token endpoint status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", time.Time{}, fmt.Errorf("vertex: decode token response: %w", err)
	}
	if parsed.Error != "" {
		return "", time.Time{}, fmt.Errorf("vertex: token error %s: %s", parsed.Error, parsed.ErrorDesc)
	}
	if parsed.AccessToken == "" {
		return "", time.Time{}, fmt.Errorf("vertex: token response missing access_token")
	}
	ttl := time.Duration(parsed.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = time.Hour
	}
	return parsed.AccessToken, time.Now().Add(ttl), nil
}
