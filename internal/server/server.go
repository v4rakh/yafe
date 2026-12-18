package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"git.myservermanager.com/varakh/yafe/internal/engine"
	"git.myservermanager.com/varakh/yafe/internal/queue"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/scheduler"
	"git.myservermanager.com/varakh/yafe/internal/secrets"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const (
	// DefaultMaxBodySize is the default limit for API request bodies in bytes.
	DefaultMaxBodySize = 5 << 20

	shutdownTimeout   = 30 * time.Second
	readHeaderTimeout = 60 * time.Second
	idleTimeout       = 2 * time.Minute // closes keep-alive connections nobody uses
	contentTypeJSON   = "application/json"

	// defaultCspValue is the CSP directive string applied when CspEnabled is true
	// and CspValue is not overridden. Suitable for a single-origin Vite/React SPA.
	defaultCspValue = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; font-src 'self'; object-src 'none'; frame-ancestors 'none'; frame-src 'self'"
)

// SecurityHeadersConfig holds configuration for security response headers on the web interface.
type SecurityHeadersConfig struct {
	CspEnabled            bool
	CspValue              string
	HstsEnabled           bool
	HstsMaxAge            time.Duration
	HstsIncludeSubDomains bool
	HstsPreload           bool
}

// Config holds server configuration.
type Config struct {
	SocketPath  string // Unix socket path (required)
	HTTPAddr    string // HTTP address (optional, empty = disabled)
	MetricsAddr string // address of the Prometheus metrics server (optional, empty = disabled)

	AllowedHosts []string // Domains the HTTP server is reachable at, only checked when Auth is nil
	MaxBodySize  int64    // Limit for API request bodies in bytes (0 = DefaultMaxBodySize)
	Version      string   // reported to MCP clients
	MCP          bool     // Serve the MCP server at /api/v1/mcp

	// Auth configuration
	SocketAuth bool               // Require auth for Unix socket
	HTTPAuth   bool               // Require auth for HTTP (always required when Auth is set)
	Auth       auth.Authenticator // nil = no API keys
	OIDC       *auth.OIDCVerifier // nil = no single sign-on
	Keys       *auth.KeyManager   // nil = no API keys managed at runtime, should also be part of Auth
	Secrets    *secrets.Manager   // nil = no secret store

	// LoginLimits for failed logins, zero values use the defaults
	LoginLimits auth.LoginLimits

	// SecurityHeaders for the web interface
	SecurityHeaders SecurityHeadersConfig
}

type Server struct {
	queue         queue.Queue
	registry      registry.FlowRegistry
	scheduler     scheduler.Service
	socketHandler http.Handler
	httpHandler   http.Handler
	config        Config
	frontendFS    fs.FS
	mcpHandler    http.Handler
	mcpSchemas    *mcp.SchemaCache // spares inferring the tools' schemas for each request's server
}

func New(q queue.Queue, reg registry.FlowRegistry, sched scheduler.Service, config Config, frontendFS fs.FS) *Server {
	s := &Server{
		queue:      q,
		registry:   reg,
		scheduler:  sched,
		config:     config,
		frontendFS: frontendFS,
	}
	if config.MCP {
		s.mcpSchemas = mcp.NewSchemaCache()
		s.mcpHandler = mcp.NewStreamableHTTPHandler(s.mcpServer, &mcp.StreamableHTTPOptions{
			Stateless:                    true,
			JSONResponse:                 true,
			PropagateRequestCancellation: true,
			// browserProtection checks the Host header without credentials, this check would turn away reverse
			// proxies on the same host
			DisableLocalhostProtection: true,
		})
	}

	// A nil pointer in the interface would count as configured
	var tokens auth.TokenVerifier
	if config.OIDC != nil {
		tokens = config.OIDC
		if s.config.SecurityHeaders.CspValue == "" {
			s.config.SecurityHeaders.CspValue = cspWithIssuer(config.OIDC.Config().IssuerURL)
		}
	}
	credentials := config.Auth != nil || tokens != nil

	// Build handlers with role requirements
	s.socketHandler = s.buildHandler(config.Auth, tokens, config.SocketAuth)
	// Configured credentials always protect HTTP, otherwise omitting the key would bypass them
	s.httpHandler = s.buildHandler(config.Auth, tokens, config.HTTPAuth || credentials)
	if !credentials {
		s.httpHandler = s.browserProtection(s.httpHandler)
	}

	return s
}

// buildHandler creates the HTTP handler with appropriate auth middleware.
func (s *Server) buildHandler(authenticator auth.Authenticator, tokens auth.TokenVerifier, required bool) http.Handler {
	// API mux with auth
	apiMux := http.NewServeMux()

	// Jobs endpoints
	apiMux.Handle("GET /api/v1/jobs",
		auth.RequireRole(auth.RoleJobsread)(http.HandlerFunc(s.handleListJobs)))
	apiMux.Handle("POST /api/v1/jobs",
		auth.RequireRole(auth.RoleJobswrite)(http.HandlerFunc(s.handleEnqueue)))
	apiMux.Handle("GET /api/v1/jobs/{id}",
		auth.RequireRole(auth.RoleJobsread)(http.HandlerFunc(s.handleGetJob)))
	apiMux.Handle("GET /api/v1/jobs/{id}/logs",
		auth.RequireRole(auth.RoleJobsread)(http.HandlerFunc(s.handleGetJobLogs)))
	apiMux.Handle("DELETE /api/v1/jobs/{id}",
		auth.RequireRole(auth.RoleJobswrite)(http.HandlerFunc(s.handleDequeue)))
	apiMux.Handle("POST /api/v1/jobs/{id}/cancel",
		auth.RequireRole(auth.RoleJobswrite)(http.HandlerFunc(s.handleCancelJob)))

	// Flows endpoints
	apiMux.Handle("GET /api/v1/flows",
		auth.RequireRole(auth.RoleFlowsread)(http.HandlerFunc(s.handleListFlows)))
	apiMux.Handle("GET /api/v1/flows/{name}",
		auth.RequireRole(auth.RoleFlowsread)(http.HandlerFunc(s.handleGetFlow)))
	apiMux.Handle("PUT /api/v1/flows/{name}",
		auth.RequireRole(auth.RoleFlowswrite)(http.HandlerFunc(s.handleAddFlow)))
	apiMux.Handle("DELETE /api/v1/flows/{name}",
		auth.RequireRole(auth.RoleFlowswrite)(http.HandlerFunc(s.handleDeleteFlow)))
	apiMux.Handle("POST /api/v1/flows/{name}/rename",
		auth.RequireRole(auth.RoleFlowswrite)(http.HandlerFunc(s.handleRenameFlow)))

	// MCP server, whose tools check the roles themselves
	if s.mcpHandler != nil {
		apiMux.Handle("/api/v1/mcp", s.mcpHandler)
	}

	// Profile endpoint (no specific role required, just valid auth)
	apiMux.HandleFunc("GET /api/v1/profile", s.handleProfile)

	// Schedules endpoints
	apiMux.Handle("GET /api/v1/schedules",
		auth.RequireRole(auth.RoleSchedulesread)(http.HandlerFunc(s.handleListSchedules)))
	apiMux.Handle("GET /api/v1/schedules/{name}",
		auth.RequireRole(auth.RoleSchedulesread)(http.HandlerFunc(s.handleGetSchedule)))
	apiMux.Handle("POST /api/v1/schedules",
		auth.RequireRole(auth.RoleScheduleswrite)(http.HandlerFunc(s.handleCreateSchedule)))
	apiMux.Handle("PUT /api/v1/schedules/{name}",
		auth.RequireRole(auth.RoleScheduleswrite)(http.HandlerFunc(s.handleUpdateSchedule)))
	apiMux.Handle("DELETE /api/v1/schedules/{name}",
		auth.RequireRole(auth.RoleScheduleswrite)(http.HandlerFunc(s.handleDeleteSchedule)))
	apiMux.Handle("POST /api/v1/schedules/{name}/enable",
		auth.RequireRole(auth.RoleScheduleswrite)(http.HandlerFunc(s.handleEnableSchedule)))
	apiMux.Handle("POST /api/v1/schedules/{name}/disable",
		auth.RequireRole(auth.RoleScheduleswrite)(http.HandlerFunc(s.handleDisableSchedule)))

	// API keys endpoints
	if s.config.Keys != nil {
		apiMux.Handle("GET /api/v1/keys",
			auth.RequireRole(auth.RoleKeysread)(http.HandlerFunc(s.handleListKeys)))
		apiMux.Handle("GET /api/v1/keys/{id}",
			auth.RequireRole(auth.RoleKeysread)(http.HandlerFunc(s.handleGetKey)))
		apiMux.Handle("POST /api/v1/keys",
			auth.RequireRole(auth.RoleKeyswrite)(http.HandlerFunc(s.handleCreateKey)))
		apiMux.Handle("PUT /api/v1/keys/{id}",
			auth.RequireRole(auth.RoleKeyswrite)(http.HandlerFunc(s.handleUpdateKey)))
		apiMux.Handle("DELETE /api/v1/keys/{id}",
			auth.RequireRole(auth.RoleKeyswrite)(http.HandlerFunc(s.handleDeleteKey)))
	}

	// Secret store endpoints
	if s.config.Secrets != nil {
		apiMux.Handle("GET /api/v1/secrets",
			auth.RequireRole(auth.RoleSecretsread)(http.HandlerFunc(s.handleListSecrets)))
		apiMux.Handle("GET /api/v1/secrets/{name}",
			auth.RequireRole(auth.RoleSecretsread)(http.HandlerFunc(s.handleGetSecret)))
		apiMux.Handle("POST /api/v1/secrets",
			auth.RequireRole(auth.RoleSecretswrite)(http.HandlerFunc(s.handleCreateSecret)))
		apiMux.Handle("PUT /api/v1/secrets/{name}",
			auth.RequireRole(auth.RoleSecretswrite)(http.HandlerFunc(s.handleUpdateSecret)))
		apiMux.Handle("DELETE /api/v1/secrets/{name}",
			auth.RequireRole(auth.RoleSecretswrite)(http.HandlerFunc(s.handleDeleteSecret)))
	}

	// Apply auth middleware and access logging to API routes
	var apiHandler = s.unmatchedAsJSON(apiMux)
	apiHandler = auth.LogAccess(apiHandler)
	apiHandler = auth.Middleware(authenticator, tokens, required, s.config.LoginLimits)(apiHandler)

	apiHandler = http.MaxBytesHandler(apiHandler, cmp.Or(s.config.MaxBodySize, DefaultMaxBodySize))
	if s.config.MetricsAddr != "" {
		// outermost, so requests turned down by auth count too
		apiHandler = instrumentRequests(apiMux, apiHandler)
	}

	// Root mux combines API (with auth) and static files (no auth)
	rootMux := http.NewServeMux()
	rootMux.Handle("/api/", apiHandler)
	rootMux.HandleFunc("GET /api/v1/auth/config", s.handleAuthConfig)

	// Serve embedded frontend if available
	if s.frontendFS != nil {
		rootMux.Handle("/", securityHeadersMiddleware(s.config.SecurityHeaders, spaFileServer(s.frontendFS)))
	}

	return telemetry.Middleware(recoveryMiddleware(rootMux))
}

// recoveryMiddleware catches panics, logs them with a stack trace, and returns a 500 JSON response.
func recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				panicErr := fmt.Errorf("%v", rec)
				stackTrace := debug.Stack()

				log.Error().Ctx(r.Context()).
					Err(panicErr).
					Str(zerolog.ErrorStackFieldName, string(stackTrace)).
					Msg("panic")

				w.Header().Set("Content-Type", contentTypeJSON)
				w.WriteHeader(http.StatusInternalServerError)
				if err := json.NewEncoder(w).Encode(ErrorResponse{Error: "panic"}); err != nil {
					log.Error().Err(err).Msg("Failed to encode JSON response")
				}
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// securityHeadersMiddleware sets Content-Security-Policy and Strict-Transport-Security
// headers for the web interface when the respective options are enabled.
func securityHeadersMiddleware(cfg SecurityHeadersConfig, next http.Handler) http.Handler {
	cspValue := cfg.CspValue
	if cspValue == "" {
		cspValue = defaultCspValue
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.CspEnabled {
			w.Header().Set("Content-Security-Policy", cspValue)
		}
		if cfg.HstsEnabled {
			hstsValue := fmt.Sprintf("max-age=%d", int(cfg.HstsMaxAge.Seconds()))
			if cfg.HstsIncludeSubDomains {
				hstsValue += "; includeSubDomains"
			}
			if cfg.HstsPreload {
				hstsValue += "; preload"
			}
			w.Header().Set("Strict-Transport-Security", hstsValue)
		}
		next.ServeHTTP(w, r)
	})
}

// spaFileServer serves static files with SPA fallback to index.html.
func spaFileServer(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}

		// Try to open the file
		f, err := fsys.Open(path)
		if err == nil {
			// File exists, check if it's a directory
			stat, err := f.Stat()
			f.Close() //nolint:errcheck,gosec
			if err == nil && !stat.IsDir() {
				// It's a file - serve it normally
				http.FileServerFS(fsys).ServeHTTP(w, r)
				return
			}
		}

		// File not found - check if this is an asset request
		// Assets (with file extensions) should return 404, not fallback to index.html
		if strings.Contains(path, ".") {
			// Has a file extension - likely an asset that's missing
			http.NotFound(w, r)
			return
		}

		// No file extension - serve index.html for SPA routing
		indexPath := "index.html"
		indexFile, err := fsys.Open(indexPath)
		if err != nil {
			http.Error(w, "index.html not found", http.StatusNotFound)
			return
		}
		defer indexFile.Close() //nolint:errcheck

		stat, err := indexFile.Stat()
		if err != nil {
			http.Error(w, "failed to stat index.html", http.StatusInternalServerError)
			return
		}

		http.ServeContent(w, r, indexPath, stat.ModTime(), indexFile.(io.ReadSeeker))
	})
}

// Run serves until ctx is done. Only the owner may connect to the Unix socket whatever the umask, as the socket may
// skip auth.
func (s *Server) Run(ctx context.Context) error {
	var unixServer *http.Server
	var unixListener net.Listener
	var httpServer *http.Server
	var httpListener net.Listener
	var metricsServer *http.Server
	var err error

	// Channel to collect server errors
	errCh := make(chan error, 3)

	// Start Unix socket server if configured
	if s.config.SocketPath != "" {
		// Create socket directory
		socketDir := filepath.Dir(s.config.SocketPath)
		if err := os.MkdirAll(socketDir, 0700); err != nil {
			return err
		}

		// Remove stale socket file
		if err := os.Remove(s.config.SocketPath); err != nil && !os.IsNotExist(err) {
			return err
		}

		// Listen on Unix socket
		lc := &net.ListenConfig{}
		unixListener, err = lc.Listen(ctx, "unix", s.config.SocketPath)
		if err != nil {
			return err
		}
		defer os.Remove(s.config.SocketPath) //nolint:errcheck
		if err := os.Chmod(s.config.SocketPath, 0600); err != nil {
			return err
		}

		log.Info().Str("socket", s.config.SocketPath).Msg("Listening on Unix socket")
		unixServer = &http.Server{Handler: s.socketHandler} //nolint:gosec

		go func() {
			if err := unixServer.Serve(unixListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	// Start HTTP server if configured
	if s.config.HTTPAddr != "" {
		lc := &net.ListenConfig{}
		httpListener, err = lc.Listen(ctx, "tcp", s.config.HTTPAddr)
		if err != nil {
			if unixListener != nil {
				unixListener.Close() //nolint:errcheck,gosec
			}
			return err
		}
		httpServer = &http.Server{Handler: s.httpHandler, ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout}
		log.Info().Str("addr", s.config.HTTPAddr).Msg("Listening on HTTP")

		go func() {
			if err := httpServer.Serve(httpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	// Start metrics server if configured, on its own address so an ingress for the API does not expose it
	if s.config.MetricsAddr != "" {
		lc := &net.ListenConfig{}
		metricsListener, err := lc.Listen(ctx, "tcp", s.config.MetricsAddr)
		if err != nil {
			for _, l := range []net.Listener{unixListener, httpListener} {
				if l != nil {
					l.Close() //nolint:errcheck,gosec
				}
			}
			return err
		}
		metricsServer = &http.Server{Handler: metricsHandler(), ReadHeaderTimeout: readHeaderTimeout, IdleTimeout: idleTimeout}
		log.Info().Str("addr", s.config.MetricsAddr).Msg("Serving metrics")

		go func() {
			if err := metricsServer.Serve(metricsListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	// Wait for shutdown signal or error
	select {
	case <-ctx.Done():
		log.Info().Msg("Server shutting down")
	case err := <-errCh:
		return err
	}

	// Graceful shutdown
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	var shutdownErr error
	if unixServer != nil {
		if err := unixServer.Shutdown(shutdownCtx); err != nil {
			shutdownErr = err
		}
	}
	if httpServer != nil {
		if err := httpServer.Shutdown(shutdownCtx); err != nil && shutdownErr == nil {
			shutdownErr = err
		}
	}
	if metricsServer != nil {
		if err := metricsServer.Shutdown(shutdownCtx); err != nil && shutdownErr == nil {
			shutdownErr = err
		}
	}

	return shutdownErr
}

type EnqueueRequest struct {
	Flow   string            `json:"flow"`
	Inputs map[string]string `json:"inputs,omitempty"`
}

type EnqueueResponse struct {
	JobID string `json:"job_id"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}

func (s *Server) handleEnqueue(w http.ResponseWriter, r *http.Request) {
	var req EnqueueRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Flow == "" {
		s.writeError(w, http.StatusBadRequest, "flow is required")
		return
	}

	job, err := s.queue.Enqueue(r.Context(), req.Flow, req.Inputs)
	if err != nil {
		if errors.Is(err, registry.ErrFlowNotFound) {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		if errors.Is(err, registry.ErrInvalidFlowName) || errors.Is(err, queue.ErrInvalidInput) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to enqueue job")
		s.writeError(w, http.StatusInternalServerError, "failed to enqueue job")
		return
	}
	log.Info().Ctx(r.Context()).
		Str("job_id", job.ID).
		Str("flow", job.Flow).
		Msg("Job enqueued")

	s.writeJSON(w, http.StatusAccepted, EnqueueResponse{JobID: job.ID})
}

type jobWithStatus struct {
	*queue.Job
	Status queue.JobStatus `json:"status"`
	// TraceParent hides the job's, which only the worker needs: shallower fields win in encoding/json
	TraceParent string `json:"traceparent,omitempty"`
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	statusParams := r.URL.Query()["status"]

	var statuses []queue.JobStatus
	for _, param := range statusParams {
		status, err := queue.ParseJobStatus(param)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		statuses = append(statuses, status)
	}

	jobs, err := s.listJobs(r.Context(), statuses)
	if err != nil {
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to list jobs")
		s.writeError(w, http.StatusInternalServerError, "failed to list jobs")
		return
	}

	s.writeJSON(w, http.StatusOK, jobs)
}

// listJobs returns the jobs with one of statuses, or all jobs without statuses, newest first.
func (s *Server) listJobs(ctx context.Context, statuses []queue.JobStatus) ([]jobWithStatus, error) {
	if len(statuses) == 0 {
		statuses = queue.JobStatusValues()
	}

	jobs := []jobWithStatus{}
	for _, status := range statuses {
		statusJobs, err := s.queue.ListJobs(ctx, status)
		if err != nil {
			return nil, err
		}
		for _, job := range statusJobs {
			jobs = append(jobs, jobWithStatus{Job: job, Status: status})
		}
	}

	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].CreatedAt.After(jobs[j].CreatedAt)
	})
	return jobs, nil
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if jobID == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	job, status, err := s.queue.GetJob(r.Context(), jobID)
	if err != nil {
		if errors.Is(err, queue.ErrJobNotFound) {
			s.writeError(w, http.StatusNotFound, "job not found")
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to get job")
		s.writeError(w, http.StatusInternalServerError, "failed to get job")
		return
	}

	s.writeJSON(w, http.StatusOK, jobWithStatus{Job: job, Status: status})
}

// errLogsNotReady is returned for the logs of jobs which didn't finish yet.
var errLogsNotReady = errors.New("job logs not yet available")

func (s *Server) handleGetJobLogs(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if jobID == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	logs, err := s.jobLogs(r.Context(), jobID)
	if err != nil {
		switch {
		case errors.Is(err, queue.ErrJobNotFound):
			s.writeError(w, http.StatusNotFound, "job not found")
		case errors.Is(err, errLogsNotReady):
			s.writeError(w, http.StatusTooEarly, err.Error())
		default:
			log.Error().Ctx(r.Context()).Err(err).Msg("Failed to get job logs")
			s.writeError(w, http.StatusInternalServerError, "failed to get job logs")
		}
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(logs); err != nil { //nolint:gosec
		log.Warn().Ctx(r.Context()).Err(err).Str("job_id", jobID).Msg("Failed to write job logs response")
	}
}

// jobLogs returns the logs of a finished job.
func (s *Server) jobLogs(ctx context.Context, jobID string) ([]byte, error) {
	_, status, err := s.queue.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if status == queue.JobStatusPending || status == queue.JobStatusRunning {
		return nil, errLogsNotReady
	}
	return s.queue.GetJobLogs(ctx, jobID)
}

func (s *Server) handleDequeue(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if jobID == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	if err := s.queue.DeleteJob(r.Context(), jobID); err != nil {
		switch {
		case errors.Is(err, queue.ErrJobNotFound):
			s.writeError(w, http.StatusNotFound, "job not found")
		case errors.Is(err, queue.ErrJobRunning):
			s.writeError(w, http.StatusConflict, "job is running, cancel it first")
		default:
			log.Error().Ctx(r.Context()).Err(err).Msg("Failed to delete job")
			s.writeError(w, http.StatusInternalServerError, "failed to delete job")
		}
		return
	}

	log.Info().Str("job_id", jobID).Msg("Job deleted")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if jobID == "" {
		s.writeError(w, http.StatusBadRequest, "job id is required")
		return
	}

	if err := s.queue.CancelJob(r.Context(), jobID); err != nil {
		switch {
		case errors.Is(err, queue.ErrJobNotFound):
			s.writeError(w, http.StatusNotFound, "job not found")
		case errors.Is(err, queue.ErrJobFinished):
			s.writeError(w, http.StatusConflict, "job already finished")
		default:
			log.Error().Ctx(r.Context()).Err(err).Msg("Failed to cancel job")
			s.writeError(w, http.StatusInternalServerError, "failed to cancel job")
		}
		return
	}

	log.Info().Str("job_id", jobID).Msg("Job cancel requested")
	// A running job stops and is marked as failed afterwards
	w.WriteHeader(http.StatusAccepted)
}

// readJSON decodes the request body, or writes an error response and returns false.
func (s *Server) readJSON(w http.ResponseWriter, r *http.Request, data any) bool {
	err := json.NewDecoder(r.Body).Decode(data)
	if err == nil {
		return true
	}

	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		s.writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
	} else {
		s.writeError(w, http.StatusBadRequest, "invalid request body")
	}
	return false
}

func (s *Server) writeJSON(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Error().Err(err).Msg("Failed to encode JSON response")
	}
}

func (s *Server) writeError(w http.ResponseWriter, code int, message string) {
	s.writeJSON(w, code, ErrorResponse{Error: message})
}

type FlowResponse struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

func (s *Server) handleListFlows(w http.ResponseWriter, r *http.Request) {
	flows, err := s.registry.List(r.Context())
	if err != nil {
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to list flows")
		s.writeError(w, http.StatusInternalServerError, "failed to list flows")
		return
	}

	s.writeJSON(w, http.StatusOK, flows)
}

func (s *Server) handleGetFlow(w http.ResponseWriter, r *http.Request) {
	flowName := r.PathValue("name")
	if flowName == "" {
		s.writeError(w, http.StatusBadRequest, "flow name is required")
		return
	}

	content, err := s.registry.Get(r.Context(), flowName)
	if err != nil {
		if errors.Is(err, registry.ErrFlowNotFound) {
			s.writeError(w, http.StatusNotFound, "flow not found")
			return
		}
		if errors.Is(err, registry.ErrInvalidFlowName) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to get flow")
		s.writeError(w, http.StatusInternalServerError, "failed to get flow")
		return
	}

	s.writeJSON(w, http.StatusOK, FlowResponse{Name: flowName, Content: string(content)})
}

type AddFlowRequest struct {
	Content string `json:"content"`
}

type RenameFlowRequest struct {
	NewName string `json:"new_name"`
}

func (s *Server) handleAddFlow(w http.ResponseWriter, r *http.Request) {
	flowName := r.PathValue("name")
	if flowName == "" {
		s.writeError(w, http.StatusBadRequest, "flow name is required")
		return
	}

	var req AddFlowRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Content == "" {
		s.writeError(w, http.StatusBadRequest, "content is required")
		return
	}

	if err := s.putFlow(r.Context(), flowName, []byte(req.Content)); err != nil {
		s.writeFlowError(w, r, err, "failed to add flow")
		return
	}
	w.WriteHeader(http.StatusCreated)
}

// errInvalidFlow is returned for flows which wouldn't run, so they fail when saved instead of with each job.
var errInvalidFlow = errors.New("invalid flow")

// putFlow adds or overwrites a flow.
func (s *Server) putFlow(ctx context.Context, name string, content []byte) error {
	if err := s.guardFlows(ctx, name); err != nil {
		return err
	}
	if _, err := engine.ParseFlow(content); err != nil {
		return fmt.Errorf("%w: %w", errInvalidFlow, err)
	}
	if err := s.registry.Add(ctx, name, content); err != nil {
		return err
	}
	log.Info().Ctx(ctx).Str("flow", name).Msg("Flow added")
	return nil
}

func (s *Server) handleDeleteFlow(w http.ResponseWriter, r *http.Request) {
	flowName := r.PathValue("name")
	if flowName == "" {
		s.writeError(w, http.StatusBadRequest, "flow name is required")
		return
	}

	if err := s.deleteFlow(r.Context(), flowName); err != nil {
		s.writeFlowError(w, r, err, "failed to delete flow")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteFlow deletes a flow together with its secret grants.
func (s *Server) deleteFlow(ctx context.Context, name string) error {
	if err := s.guardFlows(ctx, name); err != nil {
		return err
	}
	if err := s.registry.Delete(ctx, name); err != nil {
		return err
	}

	// A new flow with the same name must not get the deleted flow's secrets
	if s.config.Secrets != nil {
		if err := s.config.Secrets.RemoveFlow(ctx, name); err != nil {
			log.Error().Ctx(ctx).Err(err).Str("flow", name).Msg("Failed to remove secret grants of deleted flow")
		}
	}

	log.Info().Ctx(ctx).Str("flow", name).Msg("Flow deleted")
	return nil
}

func (s *Server) handleRenameFlow(w http.ResponseWriter, r *http.Request) {
	oldName := r.PathValue("name")
	if oldName == "" {
		s.writeError(w, http.StatusBadRequest, "flow name is required")
		return
	}

	var req RenameFlowRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.NewName == "" {
		s.writeError(w, http.StatusBadRequest, "new_name is required")
		return
	}

	if err := s.renameFlow(r.Context(), oldName, req.NewName); err != nil {
		s.writeFlowError(w, r, err, "failed to rename flow")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// renameFlow renames a flow, and moves its secret grants and schedules along.
func (s *Server) renameFlow(ctx context.Context, oldName, newName string) error {
	if err := s.guardFlows(ctx, oldName, newName); err != nil {
		return err
	}
	if err := s.registry.Rename(ctx, oldName, newName); err != nil {
		return err
	}

	if s.config.Secrets != nil {
		if err := s.config.Secrets.RenameFlow(ctx, oldName, newName); err != nil {
			log.Error().Ctx(ctx).Err(err).Msg("Failed to move secret grants after flow rename")
		}
	}

	// Update schedule references if scheduler is configured
	if s.scheduler != nil {
		if err := s.scheduler.UpdateFlowReferences(ctx, oldName, newName); err != nil {
			log.Warn().Ctx(ctx).Err(err).Msg("Failed to update schedule references after flow rename")
			// Don't fail the request - flow rename succeeded
		}
	}

	log.Info().Ctx(ctx).
		Str("old_name", oldName).
		Str("new_name", newName).
		Msg("Flow renamed")
	return nil
}

// writeFlowError answers with the status code of a flow change's error, or logs it and answers with message.
func (s *Server) writeFlowError(w http.ResponseWriter, r *http.Request, err error, message string) {
	switch {
	case errors.Is(err, errFlowGuarded):
		s.writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, registry.ErrFlowNotFound):
		s.writeError(w, http.StatusNotFound, "flow not found")
	case errors.Is(err, registry.ErrFlowExists):
		s.writeError(w, http.StatusConflict, "flow already exists")
	case errors.Is(err, registry.ErrInvalidFlowName), errors.Is(err, errInvalidFlow):
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		log.Error().Ctx(r.Context()).Err(err).Msg(message)
		s.writeError(w, http.StatusInternalServerError, message)
	}
}

// Schedule request/response types

type CreateScheduleRequest struct {
	Name       string            `json:"name"`
	Flow       string            `json:"flow"`
	Type       string            `json:"type"`
	Expression string            `json:"expression"`
	Inputs     map[string]string `json:"inputs,omitempty"`
	Enabled    bool              `json:"enabled"`
}

type UpdateScheduleRequest struct {
	Flow       string            `json:"flow"`
	Type       string            `json:"type"`
	Expression string            `json:"expression"`
	Inputs     map[string]string `json:"inputs,omitempty"`
	Enabled    bool              `json:"enabled"`
}

type ScheduleResponse struct {
	Name       string            `json:"name"`
	Flow       string            `json:"flow"`
	Type       string            `json:"type"`
	Expression string            `json:"expression"`
	Inputs     map[string]string `json:"inputs,omitempty"`
	Enabled    bool              `json:"enabled"`
	CreatedAt  time.Time         `json:"created_at"`
	LastRunAt  *time.Time        `json:"last_run_at,omitempty"`
	NextRunAt  *time.Time        `json:"next_run_at,omitempty"`
}

func scheduleToResponse(s *scheduler.ScheduleWithNextRun) ScheduleResponse {
	return ScheduleResponse{
		Name:       s.Name,
		Flow:       s.Flow,
		Type:       string(s.Type),
		Expression: s.Expression,
		Inputs:     s.Inputs,
		Enabled:    s.Enabled,
		CreatedAt:  s.CreatedAt,
		LastRunAt:  s.LastRunAt,
		NextRunAt:  s.NextRunAt,
	}
}

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler not configured")
		return
	}

	schedules, err := s.scheduler.List(r.Context())
	if err != nil {
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to list schedules")
		s.writeError(w, http.StatusInternalServerError, "failed to list schedules")
		return
	}

	response := make([]ScheduleResponse, 0, len(schedules))
	for _, sched := range schedules {
		response = append(response, scheduleToResponse(sched))
	}

	s.writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleGetSchedule(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler not configured")
		return
	}

	scheduleName := r.PathValue("name")
	if scheduleName == "" {
		s.writeError(w, http.StatusBadRequest, "schedule name is required")
		return
	}

	sched, err := s.scheduler.Get(r.Context(), scheduleName)
	if err != nil {
		if errors.Is(err, scheduler.ErrScheduleNotFound) {
			s.writeError(w, http.StatusNotFound, "schedule not found")
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleName) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to get schedule")
		s.writeError(w, http.StatusInternalServerError, "failed to get schedule")
		return
	}

	s.writeJSON(w, http.StatusOK, scheduleToResponse(sched))
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler not configured")
		return
	}

	var req CreateScheduleRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Name == "" {
		s.writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if req.Flow == "" {
		s.writeError(w, http.StatusBadRequest, "flow is required")
		return
	}
	if req.Type == "" {
		s.writeError(w, http.StatusBadRequest, "type is required")
		return
	}
	if req.Expression == "" {
		s.writeError(w, http.StatusBadRequest, "expression is required")
		return
	}

	sched := &scheduler.Schedule{
		Name:       req.Name,
		Flow:       req.Flow,
		Type:       scheduler.ScheduleType(req.Type),
		Expression: req.Expression,
		Inputs:     req.Inputs,
		Enabled:    req.Enabled,
	}

	if err := s.scheduler.Create(r.Context(), sched); err != nil {
		if errors.Is(err, scheduler.ErrScheduleExists) {
			s.writeError(w, http.StatusConflict, "schedule already exists")
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleName) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleType) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, scheduler.ErrInvalidExpression) || errors.Is(err, queue.ErrInvalidInput) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, scheduler.ErrFlowNotFound) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to create schedule")
		s.writeError(w, http.StatusInternalServerError, "failed to create schedule")
		return
	}

	w.WriteHeader(http.StatusCreated)
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler not configured")
		return
	}

	scheduleName := r.PathValue("name")
	if scheduleName == "" {
		s.writeError(w, http.StatusBadRequest, "schedule name is required")
		return
	}

	var req UpdateScheduleRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	if req.Flow == "" {
		s.writeError(w, http.StatusBadRequest, "flow is required")
		return
	}
	if req.Type == "" {
		s.writeError(w, http.StatusBadRequest, "type is required")
		return
	}
	if req.Expression == "" {
		s.writeError(w, http.StatusBadRequest, "expression is required")
		return
	}

	sched := &scheduler.Schedule{
		Name:       scheduleName,
		Flow:       req.Flow,
		Type:       scheduler.ScheduleType(req.Type),
		Expression: req.Expression,
		Inputs:     req.Inputs,
		Enabled:    req.Enabled,
	}

	if err := s.scheduler.Update(r.Context(), sched); err != nil {
		if errors.Is(err, scheduler.ErrScheduleNotFound) {
			s.writeError(w, http.StatusNotFound, "schedule not found")
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleName) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleType) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, scheduler.ErrInvalidExpression) || errors.Is(err, queue.ErrInvalidInput) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, scheduler.ErrFlowNotFound) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to update schedule")
		s.writeError(w, http.StatusInternalServerError, "failed to update schedule")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler not configured")
		return
	}

	scheduleName := r.PathValue("name")
	if scheduleName == "" {
		s.writeError(w, http.StatusBadRequest, "schedule name is required")
		return
	}

	if err := s.scheduler.Delete(r.Context(), scheduleName); err != nil {
		if errors.Is(err, scheduler.ErrScheduleNotFound) {
			s.writeError(w, http.StatusNotFound, "schedule not found")
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleName) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to delete schedule")
		s.writeError(w, http.StatusInternalServerError, "failed to delete schedule")
		return
	}

	log.Info().Str("schedule", scheduleName).Msg("Schedule deleted")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleEnableSchedule(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler not configured")
		return
	}

	scheduleName := r.PathValue("name")
	if scheduleName == "" {
		s.writeError(w, http.StatusBadRequest, "schedule name is required")
		return
	}

	if err := s.scheduler.Enable(r.Context(), scheduleName); err != nil {
		if errors.Is(err, scheduler.ErrScheduleNotFound) {
			s.writeError(w, http.StatusNotFound, "schedule not found")
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleName) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to enable schedule")
		s.writeError(w, http.StatusInternalServerError, "failed to enable schedule")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDisableSchedule(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		s.writeError(w, http.StatusServiceUnavailable, "scheduler not configured")
		return
	}

	scheduleName := r.PathValue("name")
	if scheduleName == "" {
		s.writeError(w, http.StatusBadRequest, "schedule name is required")
		return
	}

	if err := s.scheduler.Disable(r.Context(), scheduleName); err != nil {
		if errors.Is(err, scheduler.ErrScheduleNotFound) {
			s.writeError(w, http.StatusNotFound, "schedule not found")
			return
		}
		if errors.Is(err, scheduler.ErrInvalidScheduleName) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		log.Error().Ctx(r.Context()).Err(err).Msg("Failed to disable schedule")
		s.writeError(w, http.StatusInternalServerError, "failed to disable schedule")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// ProfileResponse represents the authenticated user's profile.
type ProfileResponse struct {
	Username string   `json:"username"`
	Roles    []string `json:"roles"`
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	user := auth.GetUserFromContext(r.Context())

	if user == nil {
		// No user in context means auth is not required for this transport.
		// Return empty profile to indicate no authentication needed.
		s.writeJSON(w, http.StatusOK, ProfileResponse{
			Username: "",
			Roles:    []string{},
		})
		return
	}

	// Convert roles to strings
	roles := make([]string, len(user.Roles))
	for i, role := range user.Roles {
		roles[i] = string(role)
	}

	s.writeJSON(w, http.StatusOK, ProfileResponse{
		Username: user.Name,
		Roles:    roles,
	})
}

// unmatchedAsJSON answers requests without a route in JSON like every handler, instead of the mux's plain text.
func (s *Server) unmatchedAsJSON(mux *http.ServeMux) http.Handler {
	routed := otelhttp.RouteMiddleware(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler, pattern := mux.Handler(r)
		if pattern != "" {
			// through the mux, which sets the path values
			routed.ServeHTTP(w, r)
			return
		}

		// the mux's handler sets the status and headers such as Allow, only its text body is replaced
		status := &statusOnlyWriter{ResponseWriter: w, code: http.StatusNotFound}
		handler.ServeHTTP(status, r)
		s.writeError(w, status.code, strings.ToLower(http.StatusText(status.code)))
	})
}

// statusOnlyWriter keeps the status code and headers, but drops the body.
type statusOnlyWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusOnlyWriter) WriteHeader(code int) { w.code = code }

func (w *statusOnlyWriter) Write(b []byte) (int, error) { return len(b), nil }
