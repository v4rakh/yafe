package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	golog "log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"git.myservermanager.com/varakh/yafe/client"
	"git.myservermanager.com/varakh/yafe/internal/auth"
	"git.myservermanager.com/varakh/yafe/internal/engine"
	"git.myservermanager.com/varakh/yafe/internal/frontend"
	"git.myservermanager.com/varakh/yafe/internal/output"
	"git.myservermanager.com/varakh/yafe/internal/queue"
	"git.myservermanager.com/varakh/yafe/internal/registry"
	"git.myservermanager.com/varakh/yafe/internal/scheduler"
	"git.myservermanager.com/varakh/yafe/internal/secrets"
	"git.myservermanager.com/varakh/yafe/internal/server"
	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

// defaultHTTPListen is where the daemon listens and clients connect without other settings.
const defaultHTTPListen = "127.0.0.1:8080"

const (
	Name    = "YaFE"
	Version = "0.2.0"

	// Serve command flags
	flagQueueDir           = "queue-dir"
	flagFlowsDir           = "flows-dir"
	flagCleanupDone        = "cleanup-done"
	flagCleanupFailed      = "cleanup-failed"
	flagCleanupTools       = "cleanup-tools"
	flagPollInterval       = "poll-interval"
	flagWorkers            = "workers"
	flagStepEnv            = "step-env"
	flagStepSandbox        = "step-sandbox"
	flagStepSandboxPaths   = "step-sandbox-paths"
	flagStepSandboxRWPaths = "step-sandbox-rw-paths"
	flagStepTimeout        = "step-timeout"
	flagToolCacheDir       = "tool-cache-dir"
	flagToolTimeout        = "tool-timeout"
	flagSocket             = "socket"
	flagSocketFile         = "socket-file"
	flagHTTP               = "http"
	flagHTTPListen         = "http-listen"
	flagHTTPAllowedHosts   = "http-allowed-hosts"
	flagHTTPMaxBodySize    = "http-max-body-size"
	flagMetrics            = "metrics"
	flagMetricsListen      = "metrics-listen"
	flagMCP                = "mcp"

	// Client connection flags (for jobs/flows commands)
	flagClientSocket = "socket"
	flagClientHTTP   = "http"
	flagAPIKey       = "api-key"

	// Command-specific flags
	flagInput  = "input"
	flagStatus = "status"
	flagRaw    = "raw"

	// Auth flags (serve command)
	flagAuthUser             = "auth-user"
	flagAuthKey              = "auth-key"
	flagAuthRole             = "auth-role"
	flagAuthFile             = "auth-file"
	flagSocketAuth           = "auth-socket"
	flagHTTPAuth             = "auth-http"
	flagAuthTrustedProxies   = "auth-trusted-proxies"
	flagAuthLimitMaxFailures = "auth-limit-max-failures"
	flagAuthLimitWindow      = "auth-limit-window"
	flagAuthLimitMaxClients  = "auth-limit-max-clients"
	flagAuthLimitMaxChecks   = "auth-limit-max-checks"
	flagAuthLimitCheckWait   = "auth-limit-check-wait"
	flagAuthKeysFile         = "auth-keys-file"
	flagSecretsFile          = "secrets-file"
	flagAuthOIDCIssuerURL    = "auth-oidc-issuer-url"
	flagAuthOIDCClientID     = "auth-oidc-client-id"
	flagAuthOIDCAudience     = "auth-oidc-audience"
	flagAuthOIDCScopes       = "auth-oidc-scopes"
	flagAuthOIDCUserClaim    = "auth-oidc-username-claim"
	flagAuthOIDCRolesClaim   = "auth-oidc-roles-claim"
	flagAuthOIDCRolePrefix   = "auth-oidc-role-prefix"
	flagAuthOIDCTimeout      = "auth-oidc-discovery-timeout"

	// Security header flags (serve command)
	flagShCspEnabled           = "sh-csp-enabled"
	flagShCspValue             = "sh-csp-value"
	flagShHstsEnabled          = "sh-hsts-enabled"
	flagShHstsMaxAge           = "sh-hsts-max-age"
	flagShHstsIncludeSubDomain = "sh-hsts-include-sub-domains"
	flagShHstsPreload          = "sh-hsts-preload"

	// Auth hash command flags
	flagKey = "key"

	// Schedule command flags
	flagFlow     = "flow"
	flagCron     = "cron"
	flagInterval = "interval"
	flagDisabled = "disabled"

	// Environment variables (client)
	envSocket = "YAFE_SOCKET"
	envHTTP   = "YAFE_HTTP"
	envAPIKey = "YAFE_API_KEY" //nolint:gosec

	// Environment variables (serve)
	envSocketEnabled        = "YAFE_SOCKET_ENABLED"
	envSocketFile           = "YAFE_SOCKET_FILE"
	envHTTPEnabled          = "YAFE_HTTP_ENABLED"
	envHTTPListen           = "YAFE_HTTP_LISTEN"
	envHTTPAllowedHosts     = "YAFE_HTTP_ALLOWED_HOSTS"
	envHTTPMaxBodySize      = "YAFE_HTTP_MAX_BODY_SIZE"
	envMetricsEnabled       = "YAFE_METRICS_ENABLED"
	envMetricsListen        = "YAFE_METRICS_LISTEN"
	envMCPEnabled           = "YAFE_MCP_ENABLED"
	envQueueDir             = "YAFE_QUEUE_DIR"
	envFlowsDir             = "YAFE_FLOWS_DIR"
	envSchedulesDir         = "YAFE_SCHEDULES_DIR"
	envCleanupDone          = "YAFE_CLEANUP_DONE"
	envCleanupFailed        = "YAFE_CLEANUP_FAILED"
	envCleanupTools         = "YAFE_CLEANUP_TOOLS"
	envPollInterval         = "YAFE_POLL_INTERVAL"
	envWorkers              = "YAFE_WORKERS"
	envStepEnv              = "YAFE_STEP_ENV"
	envStepSandbox          = "YAFE_STEP_SANDBOX"
	envStepSandboxPaths     = "YAFE_STEP_SANDBOX_PATHS"
	envStepSandboxRWPaths   = "YAFE_STEP_SANDBOX_RW_PATHS"
	envStepTimeout          = "YAFE_STEP_TIMEOUT"
	envToolCacheDir         = "YAFE_TOOL_CACHE_DIR"
	envToolTimeout          = "YAFE_TOOL_TIMEOUT"
	envAuthUser             = "YAFE_AUTH_USER"
	envAuthKey              = "YAFE_AUTH_KEY"
	envAuthRole             = "YAFE_AUTH_ROLE"
	envAuthFile             = "YAFE_AUTH_FILE"
	envSocketAuth           = "YAFE_AUTH_SOCKET"
	envHTTPAuth             = "YAFE_AUTH_HTTP"
	envAuthTrustedProxies   = "YAFE_AUTH_TRUSTED_PROXIES"
	envAuthLimitMaxFailures = "YAFE_AUTH_LIMIT_MAX_FAILURES"
	envAuthLimitWindow      = "YAFE_AUTH_LIMIT_WINDOW"
	envAuthLimitMaxClients  = "YAFE_AUTH_LIMIT_MAX_CLIENTS"
	envAuthLimitMaxChecks   = "YAFE_AUTH_LIMIT_MAX_CHECKS"
	envAuthLimitCheckWait   = "YAFE_AUTH_LIMIT_CHECK_WAIT"
	envAuthKeysFile         = "YAFE_AUTH_KEYS_FILE"
	envSecretsFile          = "YAFE_SECRETS_FILE" //nolint:gosec
	envSecretsKey           = "YAFE_SECRETS_KEY"  //nolint:gosec
	envAuthOIDCIssuerURL    = "YAFE_AUTH_OIDC_ISSUER_URL"
	envAuthOIDCClientID     = "YAFE_AUTH_OIDC_CLIENT_ID"
	envAuthOIDCAudience     = "YAFE_AUTH_OIDC_AUDIENCE"
	envAuthOIDCScopes       = "YAFE_AUTH_OIDC_SCOPES"
	envAuthOIDCUserClaim    = "YAFE_AUTH_OIDC_USERNAME_CLAIM"
	envAuthOIDCRolesClaim   = "YAFE_AUTH_OIDC_ROLES_CLAIM"
	envAuthOIDCRolePrefix   = "YAFE_AUTH_OIDC_ROLE_PREFIX"
	envAuthOIDCTimeout      = "YAFE_AUTH_OIDC_DISCOVERY_TIMEOUT"

	// Environment variables (security headers)
	envShCspEnabled           = "YAFE_SH_CSP_ENABLED"
	envShCspValue             = "YAFE_SH_CSP_VALUE"
	envShHstsEnabled          = "YAFE_SH_HSTS_ENABLED"
	envShHstsMaxAge           = "YAFE_SH_HSTS_MAX_AGE"
	envShHstsIncludeSubDomain = "YAFE_SH_HSTS_INCLUDE_SUB_DOMAINS"
	envShHstsPreload          = "YAFE_SH_HSTS_PRELOAD"

	// Environment variables (system)
	envXDGRuntime   = "XDG_RUNTIME_DIR"
	envXDGStateHome = "XDG_STATE_HOME"
)

func main() {
	application := &cli.Command{
		Name:    Name,
		Usage:   "command-line interface for YaFE",
		Version: Version,
		Commands: []*cli.Command{
			runCmd,
			serveCmd,
			jobsCmd,
			flowsCmd,
			schedulesCmd,
			authCmd,
			sandboxCmd,
		},
	}

	if err := application.Run(context.Background(), os.Args); err != nil {
		golog.Fatal(err)
	}
}

// clientFlags are shared by jobs and flows commands for daemon communication.
var clientFlags = []cli.Flag{
	&cli.StringFlag{
		Name:    flagClientSocket,
		Aliases: []string{"S"},
		Usage:   "Unix socket path for daemon communication",
		Sources: cli.EnvVars(envSocket),
	},
	&cli.StringFlag{
		Name:    flagClientHTTP,
		Aliases: []string{"H"},
		Usage:   "HTTP URL for daemon communication (e.g., http://localhost:8080)",
		Sources: cli.EnvVars(envHTTP),
	},
	&cli.StringFlag{
		Name:    flagAPIKey,
		Usage:   "API key for authentication",
		Sources: cli.EnvVars(envAPIKey),
	},
}

var jobsCmd = &cli.Command{
	Name:  "jobs",
	Usage: "manage jobs in the queue",
	Flags: clientFlags,
	Commands: []*cli.Command{
		jobsListCmd,
		jobsEnqueueCmd,
		jobsGetCmd,
		jobsLogsCmd,
		jobsCancelCmd,
		jobsDequeueCmd,
	},
}

var flowsCmd = &cli.Command{
	Name:  "flows",
	Usage: "manage flow definitions",
	Flags: clientFlags,
	Commands: []*cli.Command{
		flowsListCmd,
		flowsGetCmd,
		flowsAddCmd,
		flowsRenameCmd,
		flowsRemoveCmd,
	},
}

var schedulesCmd = &cli.Command{
	Name:  "schedules",
	Usage: "manage schedules",
	Flags: clientFlags,
	Commands: []*cli.Command{
		schedulesListCmd,
		schedulesGetCmd,
		schedulesAddCmd,
		schedulesUpdateCmd,
		schedulesRemoveCmd,
		schedulesEnableCmd,
		schedulesDisableCmd,
	},
}

// stepEnvFlag is shared by run and serve, so a flow gets the same environment in both.
var stepEnvFlag = &cli.StringSliceFlag{
	Name:    flagStepEnv,
	Value:   engine.DefaultStepEnv,
	Usage:   "names of the environment variables steps get from yafe, others are left out",
	Sources: cli.EnvVars(envStepEnv),
}

// stepTimeoutFlag is shared by run and serve.
var stepTimeoutFlag = &cli.DurationFlag{
	Name:    flagStepTimeout,
	Usage:   "longest time a step may run, also if its own timeout is longer, 0 = no limit",
	Sources: cli.EnvVars(envStepTimeout),
}

// toolCacheDirFlag is shared by run and serve.
var toolCacheDirFlag = &cli.StringFlag{
	Name:    flagToolCacheDir,
	Usage:   "directory which keeps tool downloads with a sha256 for later runs (default for serve: $XDG_STATE_HOME/yafe/tools, run: none)",
	Sources: cli.EnvVars(envToolCacheDir),
}

// toolTimeoutFlag is shared by run and serve.
var toolTimeoutFlag = &cli.DurationFlag{
	Name:    flagToolTimeout,
	Usage:   "longest time an attempt to download a tool may take, 0 = no limit",
	Sources: cli.EnvVars(envToolTimeout),
}

// The step sandbox flags are shared by run and serve.
var (
	stepSandboxFlag = &cli.BoolFlag{
		Name:    flagStepSandbox,
		Usage:   "restrict the files steps can access with Landlock (Linux only)",
		Sources: cli.EnvVars(envStepSandbox),
	}
	stepSandboxPathsFlag = &cli.StringSliceFlag{
		Name:    flagStepSandboxPaths,
		Value:   engine.DefaultSandboxPaths,
		Usage:   "directories sandboxed steps can read and execute",
		Sources: cli.EnvVars(envStepSandboxPaths),
	}
	stepSandboxRWPathsFlag = &cli.StringSliceFlag{
		Name:    flagStepSandboxRWPaths,
		Usage:   "directories sandboxed steps can also write, besides their state directory",
		Sources: cli.EnvVars(envStepSandboxRWPaths),
	}
)

// setStepSandbox turns on the sandbox of e if the flag is set, keeping steps out of the forbidden paths.
func setStepSandbox(cmd *cli.Command, e *engine.Engine, forbidden ...string) error {
	if !cmd.Bool(flagStepSandbox) {
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to find yafe's executable for the step sandbox: %w", err)
	}
	// Steps get copies of cached tools, a step changing the cache would change them for other jobs
	if e.ToolCacheDir != "" {
		forbidden = append(forbidden, e.ToolCacheDir)
	}
	sandbox := &engine.Sandbox{
		Executable: executable,
		Paths:      cmd.StringSlice(flagStepSandboxPaths),
		RWPaths:    cmd.StringSlice(flagStepSandboxRWPaths),
		Forbidden:  forbidden,
	}
	if err := sandbox.Check(); err != nil {
		return err
	}
	log.Info().Strs("paths", sandbox.Paths).Strs("rw_paths", sandbox.RWPaths).Msg("Step sandbox enabled")
	e.Sandbox = sandbox
	return nil
}

// runCmd runs a flow without a daemon. Steps run in their own session, so they don't get the terminal's signals, and
// are stopped on SIGINT and SIGTERM instead.
var runCmd = &cli.Command{
	Name:  "run",
	Usage: "run /path/to/flow.yaml directly",
	Flags: []cli.Flag{stepEnvFlag, stepTimeoutFlag, toolCacheDirFlag, toolTimeoutFlag, stepSandboxFlag, stepSandboxPathsFlag, stepSandboxRWPathsFlag},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Args().Len() != 1 {
			return cli.Exit(errors.New("exactly one flow file required - try 'run help'"), 1)
		}

		ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
		defer cancel()

		engine.ConfigureLogger(ctx)
		e := engine.NewEngine()
		e.StepEnv = cmd.StringSlice(flagStepEnv)
		e.StepTimeout = cmd.Duration(flagStepTimeout)
		e.ToolCacheDir = cmd.String(flagToolCacheDir)
		e.ToolTimeout = cmd.Duration(flagToolTimeout)

		if err := setStepSandbox(cmd, e); err != nil {
			return cli.Exit(err, 1)
		}

		var err error
		var flow *engine.Flow
		if flow, err = e.LoadFromFile(cmd.Args().First()); err != nil {
			return cli.Exit(fmt.Errorf("run failed: %w", err), 1)
		}

		if err := e.Run(ctx, flow); err != nil {
			return cli.Exit(fmt.Errorf("run failed: %w", err), 1)
		}

		return nil
	},
}

var serveCmd = &cli.Command{
	Name:  "serve",
	Usage: "start the daemon",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    flagSocket,
			Aliases: []string{"S"},
			Usage:   "enable Unix socket listener",
			Sources: cli.EnvVars(envSocketEnabled),
		},
		&cli.StringFlag{
			Name:    flagSocketFile,
			Usage:   "Unix socket path (default: $XDG_RUNTIME_DIR/yafe/yafe.sock)",
			Sources: cli.EnvVars(envSocketFile),
		},
		&cli.BoolFlag{
			Name:    flagHTTP,
			Aliases: []string{"H"},
			Value:   true,
			Usage:   "enable HTTP listener",
			Sources: cli.EnvVars(envHTTPEnabled),
		},
		&cli.StringFlag{
			Name:    flagHTTPListen,
			Value:   defaultHTTPListen,
			Usage:   "HTTP listen address (only used when --http is enabled)",
			Sources: cli.EnvVars(envHTTPListen),
		},
		&cli.StringSliceFlag{
			Name:    flagHTTPAllowedHosts,
			Usage:   "domains yafe is reachable at, required when using one without authentication",
			Sources: cli.EnvVars(envHTTPAllowedHosts),
		},
		&cli.Int64Flag{
			Name:    flagHTTPMaxBodySize,
			Usage:   "maximum size of API request bodies in bytes",
			Value:   server.DefaultMaxBodySize,
			Sources: cli.EnvVars(envHTTPMaxBodySize),
		},
		&cli.BoolFlag{
			Name:    flagMetrics,
			Usage:   "serve Prometheus metrics under /metrics on their own listener",
			Sources: cli.EnvVars(envMetricsEnabled),
		},
		&cli.StringFlag{
			Name:    flagMetricsListen,
			Value:   "127.0.0.1:9090",
			Usage:   "metrics listen address (only used when --metrics is enabled)",
			Sources: cli.EnvVars(envMetricsListen),
		},
		&cli.BoolFlag{
			Name:    flagMCP,
			Usage:   "serve an MCP server for AI agents at /api/v1/mcp",
			Sources: cli.EnvVars(envMCPEnabled),
		},
		&cli.StringFlag{
			Name:    flagQueueDir,
			Aliases: []string{"q"},
			Value:   "",
			Usage:   "queue directory (default: $XDG_STATE_HOME/yafe/queue)",
			Sources: cli.EnvVars(envQueueDir),
		},
		&cli.StringFlag{
			Name:    flagFlowsDir,
			Aliases: []string{"f"},
			Value:   "",
			Usage:   "flows directory (default: $XDG_STATE_HOME/yafe/flows)",
			Sources: cli.EnvVars(envFlowsDir),
		},
		&cli.StringFlag{
			Name:    "schedules-dir",
			Value:   "",
			Usage:   "schedules directory (default: $XDG_STATE_HOME/yafe/schedules)",
			Sources: cli.EnvVars(envSchedulesDir),
		},
		&cli.DurationFlag{
			Name:    flagCleanupDone,
			Value:   7 * 24 * time.Hour,
			Usage:   "retention period for completed jobs (0 to keep them)",
			Sources: cli.EnvVars(envCleanupDone),
		},
		&cli.DurationFlag{
			Name:    flagCleanupFailed,
			Value:   30 * 24 * time.Hour,
			Usage:   "retention period for failed jobs (0 to keep them)",
			Sources: cli.EnvVars(envCleanupFailed),
		},
		&cli.DurationFlag{
			Name:    flagCleanupTools,
			Value:   30 * 24 * time.Hour,
			Usage:   "retention period for tool downloads no job used (0 to keep them)",
			Sources: cli.EnvVars(envCleanupTools),
		},
		&cli.DurationFlag{
			Name:    flagPollInterval,
			Value:   queue.DefaultWorkerConfig().PollInterval,
			Usage:   "interval for polling the queue for new jobs",
			Sources: cli.EnvVars(envPollInterval),
		},
		&cli.IntFlag{
			Name:    flagWorkers,
			Value:   queue.DefaultWorkerConfig().Workers,
			Usage:   "number of jobs to run at the same time",
			Sources: cli.EnvVars(envWorkers),
		},
		stepEnvFlag,
		stepTimeoutFlag,
		toolCacheDirFlag,
		toolTimeoutFlag,
		stepSandboxFlag,
		stepSandboxPathsFlag,
		stepSandboxRWPathsFlag,
		// Auth flags
		&cli.StringFlag{
			Name:    flagAuthUser,
			Usage:   "single user name for auth",
			Sources: cli.EnvVars(envAuthUser),
		},
		&cli.StringFlag{
			Name:    flagAuthKey,
			Usage:   "single user bcrypt-hashed key",
			Sources: cli.EnvVars(envAuthKey),
		},
		&cli.StringFlag{
			Name:    flagAuthRole,
			Usage:   "single user roles (comma-separated)",
			Sources: cli.EnvVars(envAuthRole),
		},
		&cli.StringFlag{
			Name:    flagAuthFile,
			Usage:   "path to auth file (user:hash:roles format)",
			Sources: cli.EnvVars(envAuthFile),
		},
		&cli.BoolFlag{
			Name:    flagSocketAuth,
			Usage:   "require authentication for Unix socket",
			Sources: cli.EnvVars(envSocketAuth),
		},
		&cli.BoolFlag{
			Name:    flagHTTPAuth,
			Usage:   "require authentication for HTTP (always required when --auth-file, --auth-user or --auth-oidc-issuer-url is set)",
			Sources: cli.EnvVars(envHTTPAuth),
		},
		&cli.StringSliceFlag{
			Name:    flagAuthTrustedProxies,
			Usage:   "reverse proxy IPs or CIDR ranges whose X-Forwarded-For header is used to limit failed logins",
			Sources: cli.EnvVars(envAuthTrustedProxies),
		},
		&cli.IntFlag{
			Name:    flagAuthLimitMaxFailures,
			Usage:   "failed logins per client IP before it is blocked",
			Value:   auth.DefaultMaxFailures,
			Sources: cli.EnvVars(envAuthLimitMaxFailures),
		},
		&cli.DurationFlag{
			Name:    flagAuthLimitWindow,
			Usage:   "time after which failed logins are forgotten",
			Value:   auth.DefaultWindow,
			Sources: cli.EnvVars(envAuthLimitWindow),
		},
		&cli.IntFlag{
			Name:    flagAuthLimitMaxClients,
			Usage:   "client IPs with failed logins to track, new ones are blocked when exceeded",
			Value:   auth.DefaultMaxClients,
			Sources: cli.EnvVars(envAuthLimitMaxClients),
		},
		&cli.IntFlag{
			Name:    flagAuthLimitMaxChecks,
			Usage:   "API keys checked at the same time",
			Value:   auth.DefaultMaxChecks,
			Sources: cli.EnvVars(envAuthLimitMaxChecks),
		},
		&cli.DurationFlag{
			Name:    flagAuthLimitCheckWait,
			Usage:   "time a request waits for its API key to be checked",
			Value:   auth.DefaultCheckWait,
			Sources: cli.EnvVars(envAuthLimitCheckWait),
		},
		&cli.StringFlag{
			Name:    flagAuthKeysFile,
			Usage:   "file storing the API keys managed at runtime (default: $XDG_STATE_HOME/yafe/keys.json)",
			Sources: cli.EnvVars(envAuthKeysFile),
		},
		&cli.StringFlag{
			Name:    flagSecretsFile,
			Usage:   "file storing the secret store, only used with $" + envSecretsKey + " (default: $XDG_STATE_HOME/yafe/secrets.json)",
			Sources: cli.EnvVars(envSecretsFile),
		},
		&cli.StringFlag{
			Name:    flagAuthOIDCIssuerURL,
			Usage:   "OpenID Connect issuer URL, enables signing in at an identity provider",
			Sources: cli.EnvVars(envAuthOIDCIssuerURL),
		},
		&cli.StringFlag{
			Name:    flagAuthOIDCClientID,
			Usage:   "client ID the web interface signs in with",
			Sources: cli.EnvVars(envAuthOIDCClientID),
		},
		&cli.StringFlag{
			Name:    flagAuthOIDCAudience,
			Usage:   "value expected in the aud claim of access tokens (default: client ID)",
			Sources: cli.EnvVars(envAuthOIDCAudience),
		},
		&cli.StringFlag{
			Name:    flagAuthOIDCScopes,
			Value:   "openid profile email",
			Usage:   "scopes the web interface requests",
			Sources: cli.EnvVars(envAuthOIDCScopes),
		},
		&cli.StringFlag{
			Name:    flagAuthOIDCUserClaim,
			Value:   "preferred_username",
			Usage:   "claim shown as user name, falls back to sub",
			Sources: cli.EnvVars(envAuthOIDCUserClaim),
		},
		&cli.StringFlag{
			Name:    flagAuthOIDCRolesClaim,
			Value:   "groups",
			Usage:   "claim holding the roles, a dotted path reaches nested claims",
			Sources: cli.EnvVars(envAuthOIDCRolesClaim),
		},
		&cli.StringFlag{
			Name:    flagAuthOIDCRolePrefix,
			Value:   "yafe:",
			Usage:   "prefix of role names in the roles claim, e.g. yafe:jobs:read",
			Sources: cli.EnvVars(envAuthOIDCRolePrefix),
		},
		&cli.DurationFlag{
			Name:    flagAuthOIDCTimeout,
			Value:   10 * time.Second,
			Usage:   "how long to wait for the identity provider on start, yafe doesn't start without it",
			Sources: cli.EnvVars(envAuthOIDCTimeout),
		},
		// Security header flags
		&cli.BoolFlag{
			Name:    flagShCspEnabled,
			Usage:   "emit Content-Security-Policy header for web interface responses",
			Sources: cli.EnvVars(envShCspEnabled),
		},
		&cli.StringFlag{
			Name:    flagShCspValue,
			Usage:   "Content-Security-Policy directive string (uses a strict single-origin SPA default when not set)",
			Sources: cli.EnvVars(envShCspValue),
		},
		&cli.BoolFlag{
			Name:    flagShHstsEnabled,
			Usage:   "emit Strict-Transport-Security header for web interface responses (enable only when end-user connection is HTTPS)",
			Sources: cli.EnvVars(envShHstsEnabled),
		},
		&cli.DurationFlag{
			Name:    flagShHstsMaxAge,
			Value:   8760 * time.Hour,
			Usage:   "HSTS max-age duration (how long browsers cache the HSTS policy)",
			Sources: cli.EnvVars(envShHstsMaxAge),
		},
		&cli.BoolFlag{
			Name:    flagShHstsIncludeSubDomain,
			Usage:   "append includeSubDomains to the HSTS header value",
			Sources: cli.EnvVars(envShHstsIncludeSubDomain),
		},
		&cli.BoolFlag{
			Name:    flagShHstsPreload,
			Usage:   "append preload to the HSTS header value (requires --sh-hsts-include-sub-domains)",
			Sources: cli.EnvVars(envShHstsPreload),
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if err := disableDumpable(); err != nil {
			return cli.Exit(fmt.Errorf("failed to protect process memory: %w", err), 1)
		}

		socketEnabled := cmd.Bool(flagSocket)
		socketPath := cmd.String(flagSocketFile)
		httpEnabled := cmd.Bool(flagHTTP)
		httpAddr := cmd.String(flagHTTPListen)
		queueDir := cmd.String(flagQueueDir)
		flowsDir := cmd.String(flagFlowsDir)
		schedulesDir := cmd.String("schedules-dir")
		cleanupDone := cmd.Duration(flagCleanupDone)
		cleanupFailed := cmd.Duration(flagCleanupFailed)
		pollInterval := cmd.Duration(flagPollInterval)
		workers := cmd.Int(flagWorkers)
		if workers < 1 {
			return cli.Exit(fmt.Errorf("--%s must be at least 1", flagWorkers), 1)
		}
		if pollInterval <= 0 {
			return cli.Exit(fmt.Errorf("--%s must be greater than 0", flagPollInterval), 1)
		}

		// Auth flags
		authUser := cmd.String(flagAuthUser)
		authKey := cmd.String(flagAuthKey)
		authRole := cmd.String(flagAuthRole)
		authFile := cmd.String(flagAuthFile)
		socketAuth := cmd.Bool(flagSocketAuth)
		httpAuth := cmd.Bool(flagHTTPAuth)

		// Validate at least one listener is enabled
		if !socketEnabled && !httpEnabled {
			return cli.Exit(errors.New("at least one listener must be enabled (--socket or --http)"), 1)
		}

		stateHome, err := resolveStateHome()
		if err != nil {
			return cli.Exit(err, 1)
		}

		if socketPath == "" {
			socketPath = defaultSocketPath()
		}
		if queueDir == "" {
			queueDir = filepath.Join(stateHome, "yafe", "queue")
		}
		if flowsDir == "" {
			flowsDir = filepath.Join(stateHome, "yafe", "flows")
		}
		if schedulesDir == "" {
			schedulesDir = filepath.Join(stateHome, "yafe", "schedules")
		}

		// Clear socket path if socket is disabled
		if !socketEnabled {
			socketPath = ""
		}
		// Clear HTTP address if HTTP is disabled
		if !httpEnabled {
			httpAddr = ""
		}

		// Build authenticator
		var authenticator auth.Authenticator
		var fileAuth *auth.FileAuthenticator
		if authFile != "" && authUser != "" {
			return cli.Exit(errors.New("cannot use both --auth-file and --auth-user"), 1)
		}
		if authFile != "" {
			fileAuth, err = auth.NewFileAuthenticator(authFile)
			if err != nil {
				return cli.Exit(fmt.Errorf("failed to load auth file: %w", err), 1)
			}
			authenticator = fileAuth
		} else if authUser != "" {
			if authKey == "" {
				return cli.Exit(errors.New("--auth-key required with --auth-user"), 1)
			}
			inlineAuth, err := auth.NewInlineAuthenticator(authUser, authKey, authRole)
			if err != nil {
				return cli.Exit(fmt.Errorf("failed to create auth: %w", err), 1)
			}
			authenticator = inlineAuth
		}

		var oidcVerifier *auth.OIDCVerifier
		if issuerURL := cmd.String(flagAuthOIDCIssuerURL); issuerURL != "" {
			if cmd.String(flagAuthOIDCClientID) == "" {
				return cli.Exit(fmt.Errorf("--%s required with --%s", flagAuthOIDCClientID, flagAuthOIDCIssuerURL), 1)
			}
			discoverCtx, cancelDiscover := context.WithTimeout(ctx, cmd.Duration(flagAuthOIDCTimeout))
			oidcVerifier, err = auth.NewOIDCVerifier(discoverCtx, auth.OIDCConfig{
				IssuerURL:     issuerURL,
				ClientID:      cmd.String(flagAuthOIDCClientID),
				Audience:      cmd.String(flagAuthOIDCAudience),
				Scopes:        cmd.String(flagAuthOIDCScopes),
				UsernameClaim: cmd.String(flagAuthOIDCUserClaim),
				RolesClaim:    cmd.String(flagAuthOIDCRolesClaim),
				RolePrefix:    cmd.String(flagAuthOIDCRolePrefix),
			})
			cancelDiscover()
			if err != nil {
				return cli.Exit(err, 1)
			}
		}

		var keyManager *auth.KeyManager
		keysFile := cmp.Or(cmd.String(flagAuthKeysFile), filepath.Join(stateHome, "yafe", "keys.json"))
		if authenticator != nil || oidcVerifier != nil {
			fileKeyStore, err := auth.NewFileKeyStore(keysFile)
			if err != nil {
				return cli.Exit(fmt.Errorf("failed to load API keys: %w", err), 1)
			}
			keyManager = auth.NewKeyManager(fileKeyStore)
			if authenticator != nil {
				authenticator = auth.NewMultiAuthenticator(keyManager, authenticator)
			} else {
				authenticator = keyManager
			}
		}

		// Only an environment variable: steps can read the command line, but not yafe's environment
		var secretManager *secrets.Manager
		secretsFile := cmp.Or(cmd.String(flagSecretsFile), filepath.Join(stateHome, "yafe", "secrets.json"))
		if rawKey, ok := os.LookupEnv(envSecretsKey); ok {
			_ = os.Unsetenv(envSecretsKey)
			key, err := secrets.ParseKey(rawKey)
			if err != nil {
				return cli.Exit(fmt.Errorf("invalid $%s: %w", envSecretsKey, err), 1)
			}
			fileStore, err := secrets.NewFileStore(secretsFile)
			if err != nil {
				return cli.Exit(fmt.Errorf("failed to load secrets: %w", err), 1)
			}
			if secretManager, err = secrets.NewManager(ctx, fileStore, key); err != nil {
				return cli.Exit(fmt.Errorf("failed to load secrets: %w", err), 1)
			}
		} else if _, err := os.Stat(secretsFile); err == nil {
			// Without the store, nothing guards the flows its grants name
			return cli.Exit(fmt.Errorf("$%s not set, but %s exists: set the key, or delete the file to disable the secret store",
				envSecretsKey, secretsFile), 1)
		}

		// Warn if auth required but no authenticator configured
		if (socketAuth || httpAuth) && authenticator == nil {
			return cli.Exit(errors.New("auth required but no authenticator configured (use --auth-file, --auth-user or --auth-oidc-issuer-url)"), 1)
		}

		// Steps can reach the listeners, and without auth they could grant themselves secrets
		if secretManager != nil && ((socketEnabled && !socketAuth) || (httpEnabled && authenticator == nil)) {
			return cli.Exit(fmt.Errorf("the secret store requires auth on every listener: use --%s with the socket, and credentials with HTTP",
				flagSocketAuth), 1)
		}

		maxBodySize := cmd.Int64(flagHTTPMaxBodySize)
		if maxBodySize <= 0 {
			return cli.Exit(fmt.Errorf("--%s must be greater than 0", flagHTTPMaxBodySize), 1)
		}

		trustedProxies, err := auth.ParseTrustedProxies(cmd.StringSlice(flagAuthTrustedProxies))
		if err != nil {
			return cli.Exit(fmt.Errorf("invalid --%s: %w", flagAuthTrustedProxies, err), 1)
		}
		loginLimits := auth.LoginLimits{
			MaxFailures:    cmd.Int(flagAuthLimitMaxFailures),
			Window:         cmd.Duration(flagAuthLimitWindow),
			MaxClients:     cmd.Int(flagAuthLimitMaxClients),
			MaxChecks:      cmd.Int(flagAuthLimitMaxChecks),
			CheckWait:      cmd.Duration(flagAuthLimitCheckWait),
			TrustedProxies: trustedProxies,
		}
		if err := loginLimits.Validate(); err != nil {
			return cli.Exit(err, 1)
		}

		// Initialize registry
		reg, err := registry.NewFileFlowRegistry(flowsDir)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to initialize registry: %w", err), 1)
		}

		// Initialize queue with registry
		cleanupConfig := queue.CleanupConfig{
			DoneRetention:   cleanupDone,
			FailedRetention: cleanupFailed,
		}
		jobStore, err := queue.NewFileStore(queueDir)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to initialize queue: %w", err), 1)
		}
		lock, err := lockDir(queueDir)
		if err != nil {
			return cli.Exit(err, 1)
		}
		defer lock.Close() //nolint:errcheck
		q := queue.New(jobStore, reg, cleanupConfig)

		// Initialize scheduler
		schedStore, err := scheduler.NewFileStore(schedulesDir)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to initialize scheduler store: %w", err), 1)
		}
		sched := scheduler.New(schedStore, q, reg)

		// Configure logging and initialize engine
		engine.ConfigureLogger(ctx)
		shutdownTracing, err := telemetry.Setup(ctx, Version)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to set up tracing: %w", err), 1)
		}
		defer func() {
			if err := shutdownTracing(context.WithoutCancel(ctx)); err != nil {
				log.Warn().Err(err).Msg("Failed to export the last spans")
			}
		}()
		if secretManager == nil {
			log.Warn().Msgf("$%s not set, secret store disabled", envSecretsKey)
		}
		e := engine.NewEngine()
		e.StepEnv = cmd.StringSlice(flagStepEnv)
		e.StepTimeout = cmd.Duration(flagStepTimeout)
		e.ToolCacheDir = cmp.Or(cmd.String(flagToolCacheDir), filepath.Join(stateHome, "yafe", "tools"))
		e.ToolTimeout = cmd.Duration(flagToolTimeout)
		forbidden := []string{queueDir, flowsDir, schedulesDir, keysFile, secretsFile}
		if authFile != "" {
			forbidden = append(forbidden, authFile)
		}
		if socketPath != "" {
			forbidden = append(forbidden, filepath.Dir(socketPath))
		}
		if err := setStepSandbox(cmd, e, forbidden...); err != nil {
			return cli.Exit(err, 1)
		}

		// Create worker
		workerConfig := queue.DefaultWorkerConfig()
		workerConfig.PollInterval = pollInterval
		workerConfig.Workers = workers
		if secretManager != nil {
			workerConfig.Secrets = secretManager.ForFlow
		}
		if cleanupTools := cmd.Duration(flagCleanupTools); cleanupTools > 0 {
			workerConfig.ToolCleanup = func() (int, int64, error) { return e.PruneToolCache(cleanupTools) }
		}
		w := queue.NewWorker(q, reg, e, workerConfig)

		var metricsAddr string
		if cmd.Bool(flagMetrics) {
			metricsAddr = cmd.String(flagMetricsListen)
		}

		// Create server with embedded frontend
		serverConfig := server.Config{
			SocketPath:   socketPath,
			HTTPAddr:     httpAddr,
			MetricsAddr:  metricsAddr,
			MaxBodySize:  maxBodySize,
			Version:      Version,
			MCP:          cmd.Bool(flagMCP),
			AllowedHosts: cmd.StringSlice(flagHTTPAllowedHosts),
			SocketAuth:   socketAuth,
			HTTPAuth:     httpAuth,
			Auth:         authenticator,
			OIDC:         oidcVerifier,
			Keys:         keyManager,
			Secrets:      secretManager,
			LoginLimits:  loginLimits,
			SecurityHeaders: server.SecurityHeadersConfig{
				CspEnabled:            cmd.Bool(flagShCspEnabled),
				CspValue:              cmd.String(flagShCspValue),
				HstsEnabled:           cmd.Bool(flagShHstsEnabled),
				HstsMaxAge:            cmd.Duration(flagShHstsMaxAge),
				HstsIncludeSubDomains: cmd.Bool(flagShHstsIncludeSubDomain),
				HstsPreload:           cmd.Bool(flagShHstsPreload),
			},
		}
		frontendFS, _ := fs.Sub(frontend.FrontendFS, "app/dist")
		s := server.New(q, reg, sched, serverConfig, frontendFS)

		// Handle shutdown
		ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
		defer cancel()

		if fileAuth != nil {
			go fileAuth.Watch(ctx)
		}

		// Start scheduler
		if err := sched.Start(ctx); err != nil {
			return cli.Exit(fmt.Errorf("failed to start scheduler: %w", err), 1)
		}

		// Run worker in background
		go w.Run(ctx)

		// Run server (blocks until shutdown)
		if err := s.Run(ctx); err != nil {
			return cli.Exit(fmt.Errorf("server error: %w", err), 1)
		}

		// Stop scheduler
		sched.Stop()

		// Wait for worker to finish current job
		<-w.Done()

		return nil
	},
}

var jobsEnqueueCmd = &cli.Command{
	Name:      "enqueue",
	Usage:     "enqueue a job for a flow",
	ArgsUsage: "<flow-name>", //nolint:goconst
	Flags: []cli.Flag{
		&cli.StringSliceFlag{
			Name:    flagInput,
			Aliases: []string{"i"},
			Usage:   "input key=value pairs (can be specified multiple times)",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("flow name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		flowName := cmd.Args().First()
		inputs, err := parseInputs(cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		jobID, err := c.EnqueueJob(ctx, flowName, inputs)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to enqueue job: %w", err), 1)
		}

		fmt.Printf("Job enqueued: %s\n", jobID)
		return nil
	},
}

var jobsListCmd = &cli.Command{
	Name:  "list", //nolint:goconst
	Usage: "list jobs in the queue",
	Flags: []cli.Flag{
		&cli.StringSliceFlag{
			Name:    flagStatus,
			Aliases: []string{"s"},
			Usage:   "filter by status (can be specified multiple times, default: all)",
		},
		&cli.BoolFlag{
			Name:  flagRaw,
			Usage: "output raw JSON", //nolint:goconst
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		statuses := cmd.StringSlice(flagStatus)
		jobs, err := c.ListJobs(ctx, statuses)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to list jobs: %w", err), 1)
		}

		if cmd.Bool(flagRaw) {
			if len(jobs) == 0 {
				fmt.Println("[]")
				return nil
			}
			return printJSON(jobs)
		}

		// Human-readable table output
		tbl := output.NewTable("ID", "STATUS", "FLOW", "CREATED", "STARTED", "ENDED", "ERROR")
		for _, job := range jobs {
			tbl.AddRow(
				job.ID,
				job.Status,
				job.Flow,
				output.FormatTimeValue(job.CreatedAt),
				output.FormatTime(job.StartedAt),
				output.FormatTime(job.EndedAt),
				output.TruncateString(output.FormatString(job.Error), 40),
			)
		}
		tbl.Render(os.Stdout)

		return nil
	},
}

var jobsGetCmd = &cli.Command{
	Name:      "get", //nolint:goconst
	Usage:     "get a job by ID",
	ArgsUsage: "<job-id>", //nolint:goconst
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  flagRaw,
			Usage: "output raw JSON",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("job ID required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		jobID := cmd.Args().First()
		job, err := c.GetJob(ctx, jobID)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to get job: %w", err), 1)
		}

		if cmd.Bool(flagRaw) {
			return printJSON(job)
		}

		// Human-readable key-value output
		pairs := []output.KeyValue{
			{Key: "ID", Value: job.ID},
			{Key: "Flow", Value: job.Flow},
			{Key: "Status", Value: job.Status},
			{Key: "Created", Value: output.FormatTimeValue(job.CreatedAt)},
			{Key: "Started", Value: output.FormatTime(job.StartedAt)},
			{Key: "Ended", Value: output.FormatTime(job.EndedAt)},
			{Key: "Exit Code", Value: output.FormatInt(job.ExitCode)},
			{Key: "Error", Value: output.FormatString(job.Error)},
		}
		output.PrintKeyValuesWithIndent(os.Stdout, pairs, "")

		// Print inputs if any
		if len(job.Inputs) > 0 {
			fmt.Println("Inputs:")
			// Sort keys for consistent output
			keys := make([]string, 0, len(job.Inputs))
			for k := range job.Inputs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Printf("  %s: %s\n", k, job.Inputs[k])
			}
		}

		return nil
	},
}

var jobsLogsCmd = &cli.Command{
	Name:      "logs",
	Usage:     "get logs for a completed job",
	ArgsUsage: "<job-id>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("job ID required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		jobID := cmd.Args().First()
		logs, err := c.GetJobLogs(ctx, jobID)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to get job logs: %w", err), 1)
		}

		fmt.Print(logs)
		return nil
	},
}

var jobsCancelCmd = &cli.Command{
	Name:      "cancel",
	Usage:     "cancel a pending or running job by ID, it is then marked as failed",
	ArgsUsage: "<job-id>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("job ID required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		jobID := cmd.Args().First()
		if err := c.CancelJob(ctx, jobID); err != nil {
			return cli.Exit(fmt.Errorf("failed to cancel job: %w", err), 1)
		}

		fmt.Printf("Job canceled: %s\n", jobID)
		return nil
	},
}

var jobsDequeueCmd = &cli.Command{
	Name:      "dequeue",
	Usage:     "delete a job by ID",
	ArgsUsage: "<job-id>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("job ID required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		jobID := cmd.Args().First()
		if err := c.DeleteJob(ctx, jobID); err != nil {
			return cli.Exit(fmt.Errorf("failed to delete job: %w", err), 1)
		}

		fmt.Printf("Job deleted: %s\n", jobID)
		return nil
	},
}

var flowsListCmd = &cli.Command{
	Name:  "list",
	Usage: "list all flows",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  flagRaw,
			Usage: "output raw JSON",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		flows, err := c.ListFlows(ctx)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to list flows: %w", err), 1)
		}

		if cmd.Bool(flagRaw) {
			if len(flows) == 0 {
				fmt.Println("[]")
				return nil
			}
			return printJSON(flows)
		}

		// Human-readable table output
		tbl := output.NewTable("NAME")
		for _, flow := range flows {
			tbl.AddRow(flow)
		}
		tbl.Render(os.Stdout)

		return nil
	},
}

var flowsGetCmd = &cli.Command{
	Name:      "get",
	Usage:     "get a flow by name",
	ArgsUsage: "<flow-name>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("flow name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		flowName := cmd.Args().First()
		flow, err := c.GetFlow(ctx, flowName)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to get flow: %w", err), 1)
		}

		fmt.Print(flow.Content)
		return nil
	},
}

var flowsAddCmd = &cli.Command{
	Name:      "add",
	Usage:     "add a flow from a file",
	ArgsUsage: "<flow-name> <flow-file>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Args().Len() < 2 {
			return cli.Exit(errors.New("flow name and flow file required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		flowName := cmd.Args().Get(0)
		flowFile := cmd.Args().Get(1)

		// Read flow file content
		//gosec:disable G304 -- Explicitly allowed to use any location
		content, err := os.ReadFile(flowFile)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to read flow file: %w", err), 1)
		}

		if err := c.AddFlow(ctx, flowName, content); err != nil {
			return cli.Exit(fmt.Errorf("failed to add flow: %w", err), 1)
		}

		fmt.Printf("Flow added: %s\n", flowName)
		return nil
	},
}

var flowsRenameCmd = &cli.Command{
	Name:      "rename",
	Aliases:   []string{"mv"},
	Usage:     "rename a flow",
	ArgsUsage: "<old-name> <new-name>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Args().Len() < 2 {
			return cli.Exit(errors.New("old name and new name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		oldName := cmd.Args().Get(0)
		newName := cmd.Args().Get(1)

		if err := c.RenameFlow(ctx, oldName, newName); err != nil {
			return cli.Exit(fmt.Errorf("failed to rename flow: %w", err), 1)
		}

		fmt.Printf("Flow renamed: %s -> %s\n", oldName, newName)
		return nil
	},
}

var flowsRemoveCmd = &cli.Command{
	Name:      "rm",
	Usage:     "remove a flow by name",
	ArgsUsage: "<flow-name>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("flow name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		flowName := cmd.Args().First()
		if err := c.DeleteFlow(ctx, flowName); err != nil {
			return cli.Exit(fmt.Errorf("failed to delete flow: %w", err), 1)
		}

		fmt.Printf("Flow deleted: %s\n", flowName)
		return nil
	},
}

var schedulesListCmd = &cli.Command{
	Name:  "list",
	Usage: "list all schedules",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  flagRaw,
			Usage: "output raw JSON",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		schedules, err := c.ListSchedules(ctx)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to list schedules: %w", err), 1)
		}

		if cmd.Bool(flagRaw) {
			if len(schedules) == 0 {
				fmt.Println("[]")
				return nil
			}
			return printJSON(schedules)
		}

		// Human-readable table output
		tbl := output.NewTable("NAME", "FLOW", "TYPE", "EXPRESSION", "ENABLED", "NEXT RUN")
		for _, sched := range schedules {
			enabled := "no"
			if sched.Enabled {
				enabled = "yes"
			}
			nextRun := "-"
			if sched.NextRunAt != nil {
				nextRun = output.FormatTimeValue(*sched.NextRunAt)
			}
			tbl.AddRow(
				sched.Name,
				sched.Flow,
				sched.Type,
				sched.Expression,
				enabled,
				nextRun,
			)
		}
		tbl.Render(os.Stdout)

		return nil
	},
}

var schedulesGetCmd = &cli.Command{
	Name:      "get",
	Usage:     "get a schedule by name",
	ArgsUsage: "<schedule-name>", //nolint:goconst
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  flagRaw,
			Usage: "output raw JSON",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("schedule name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		scheduleName := cmd.Args().First()
		sched, err := c.GetSchedule(ctx, scheduleName)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to get schedule: %w", err), 1)
		}

		if cmd.Bool(flagRaw) {
			return printJSON(sched)
		}

		// Human-readable key-value output
		enabled := "no"
		if sched.Enabled {
			enabled = "yes"
		}
		pairs := []output.KeyValue{
			{Key: "Name", Value: sched.Name},
			{Key: "Flow", Value: sched.Flow},
			{Key: "Type", Value: sched.Type},
			{Key: "Expression", Value: sched.Expression},
			{Key: "Enabled", Value: enabled},
			{Key: "Created", Value: output.FormatTimeValue(sched.CreatedAt)},
			{Key: "Last Run", Value: output.FormatTime(sched.LastRunAt)},
			{Key: "Next Run", Value: output.FormatTime(sched.NextRunAt)},
		}
		output.PrintKeyValuesWithIndent(os.Stdout, pairs, "")

		// Print inputs if any
		if len(sched.Inputs) > 0 {
			fmt.Println("Inputs:")
			keys := make([]string, 0, len(sched.Inputs))
			for k := range sched.Inputs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Printf("  %s: %s\n", k, sched.Inputs[k])
			}
		}

		return nil
	},
}

var schedulesAddCmd = &cli.Command{
	Name:      "add",
	Usage:     "add a new schedule",
	ArgsUsage: "<schedule-name>",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:     flagFlow,
			Aliases:  []string{"f"},
			Usage:    "flow name to trigger",
			Required: true,
		},
		&cli.StringFlag{
			Name:    flagCron,
			Aliases: []string{"c"},
			Usage:   "cron expression, 5 fields or 6 with seconds first, e.g., '0 2 * * *'",
		},
		&cli.StringFlag{
			Name:    flagInterval,
			Aliases: []string{"I"},
			Usage:   "interval duration (e.g., '5m', '1h')",
		},
		&cli.StringSliceFlag{
			Name:    flagInput,
			Aliases: []string{"i"},
			Usage:   "input key=value pairs (can be specified multiple times)",
		},
		&cli.BoolFlag{
			Name:  flagDisabled,
			Usage: "create schedule in disabled state",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("schedule name required"), 1)
		}

		cronExpr := cmd.String(flagCron)
		intervalExpr := cmd.String(flagInterval)

		if cronExpr == "" && intervalExpr == "" {
			return cli.Exit(errors.New("either --cron or --interval is required"), 1)
		}
		if cronExpr != "" && intervalExpr != "" {
			return cli.Exit(errors.New("--cron and --interval are mutually exclusive"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		scheduleName := cmd.Args().First()
		inputs, err := parseInputs(cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		var schedType, expression string
		if cronExpr != "" {
			schedType = "cron"
			expression = cronExpr
		} else {
			schedType = "interval"
			expression = intervalExpr
		}

		req := client.CreateScheduleRequest{
			Name:       scheduleName,
			Flow:       cmd.String(flagFlow),
			Type:       schedType,
			Expression: expression,
			Inputs:     inputs,
			Enabled:    !cmd.Bool(flagDisabled),
		}

		if err := c.CreateSchedule(ctx, req); err != nil {
			return cli.Exit(fmt.Errorf("failed to create schedule: %w", err), 1)
		}

		fmt.Printf("Schedule created: %s\n", scheduleName)
		return nil
	},
}

var schedulesUpdateCmd = &cli.Command{
	Name:      "update",
	Usage:     "update an existing schedule",
	ArgsUsage: "<schedule-name>",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:    flagFlow,
			Aliases: []string{"f"},
			Usage:   "flow name to trigger",
		},
		&cli.StringFlag{
			Name:    flagCron,
			Aliases: []string{"c"},
			Usage:   "cron expression, 5 fields or 6 with seconds first",
		},
		&cli.StringFlag{
			Name:    flagInterval,
			Aliases: []string{"I"},
			Usage:   "interval duration (e.g., '5m', '1h')",
		},
		&cli.StringSliceFlag{
			Name:    flagInput,
			Aliases: []string{"i"},
			Usage:   "input key=value pairs (replaces all inputs)",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("schedule name required"), 1)
		}

		cronExpr := cmd.String(flagCron)
		intervalExpr := cmd.String(flagInterval)

		if cronExpr != "" && intervalExpr != "" {
			return cli.Exit(errors.New("--cron and --interval are mutually exclusive"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		scheduleName := cmd.Args().First()

		// Get existing schedule to merge with updates
		existing, err := c.GetSchedule(ctx, scheduleName)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to get schedule: %w", err), 1)
		}

		// Apply updates
		flow := existing.Flow
		if cmd.IsSet(flagFlow) {
			flow = cmd.String(flagFlow)
		}

		schedType := existing.Type
		expression := existing.Expression
		if cronExpr != "" {
			schedType = "cron"
			expression = cronExpr
		} else if intervalExpr != "" {
			schedType = "interval"
			expression = intervalExpr
		}

		inputs := existing.Inputs
		if cmd.IsSet(flagInput) {
			var err error
			if inputs, err = parseInputs(cmd); err != nil {
				return cli.Exit(err, 1)
			}
		}

		req := client.UpdateScheduleRequest{
			Flow:       flow,
			Type:       schedType,
			Expression: expression,
			Inputs:     inputs,
			Enabled:    existing.Enabled,
		}

		if err := c.UpdateSchedule(ctx, scheduleName, req); err != nil {
			return cli.Exit(fmt.Errorf("failed to update schedule: %w", err), 1)
		}

		fmt.Printf("Schedule updated: %s\n", scheduleName)
		return nil
	},
}

var schedulesRemoveCmd = &cli.Command{
	Name:      "rm",
	Usage:     "remove a schedule by name",
	ArgsUsage: "<schedule-name>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("schedule name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		scheduleName := cmd.Args().First()
		if err := c.DeleteSchedule(ctx, scheduleName); err != nil {
			return cli.Exit(fmt.Errorf("failed to delete schedule: %w", err), 1)
		}

		fmt.Printf("Schedule deleted: %s\n", scheduleName)
		return nil
	},
}

var schedulesEnableCmd = &cli.Command{
	Name:      "enable",
	Usage:     "enable a schedule",
	ArgsUsage: "<schedule-name>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("schedule name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		scheduleName := cmd.Args().First()
		if err := c.EnableSchedule(ctx, scheduleName); err != nil {
			return cli.Exit(fmt.Errorf("failed to enable schedule: %w", err), 1)
		}

		fmt.Printf("Schedule enabled: %s\n", scheduleName)
		return nil
	},
}

var schedulesDisableCmd = &cli.Command{
	Name:      "disable",
	Usage:     "disable a schedule",
	ArgsUsage: "<schedule-name>",
	Action: func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Args().Present() {
			return cli.Exit(errors.New("schedule name required"), 1)
		}

		c, err := newClient(ctx, cmd)
		if err != nil {
			return cli.Exit(err, 1)
		}

		scheduleName := cmd.Args().First()
		if err := c.DisableSchedule(ctx, scheduleName); err != nil {
			return cli.Exit(fmt.Errorf("failed to disable schedule: %w", err), 1)
		}

		fmt.Printf("Schedule disabled: %s\n", scheduleName)
		return nil
	},
}

// newClient returns a client for the daemon the flags name, by default on the default socket. When nothing listens
// there, also when a daemon which didn't stop cleanly left the socket file, it uses the default HTTP address.
func newClient(ctx context.Context, cmd *cli.Command) (*client.Client, error) {
	apiKey := cmd.String(flagAPIKey)

	// Check for HTTP flag first (takes precedence)
	if httpURL := cmd.String(flagClientHTTP); httpURL != "" {
		return client.NewHTTPClient(httpURL, apiKey), nil
	}

	// Use Unix socket
	socketPath := cmd.String(flagClientSocket)
	if socketPath == "" {
		socketPath = defaultSocketPath()
		if !socketListens(ctx, socketPath) {
			return client.NewHTTPClient("http://"+defaultHTTPListen, apiKey), nil
		}
	}

	// Check socket exists
	if _, err := os.Stat(socketPath); os.IsNotExist(err) {
		return nil, fmt.Errorf("daemon not running (socket not found: %s)\nStart the daemon with: yafe serve", socketPath)
	}

	return client.NewUnixSocketClient(socketPath, apiKey), nil
}

// socketListens reports whether a daemon accepts connections on the Unix socket at path.
func socketListens(ctx context.Context, path string) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", path)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func defaultSocketPath() string {
	runtimeDir := os.Getenv(envXDGRuntime)
	if runtimeDir == "" {
		// Fallback for systems without XDG_RUNTIME_DIR
		runtimeDir = fmt.Sprintf("/tmp/yafe-%d", os.Getuid())
	}
	return filepath.Join(runtimeDir, "yafe", "yafe.sock")
}

func resolveStateHome() (string, error) {
	stateHome := os.Getenv(envXDGStateHome)
	if stateHome == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot determine home directory: %w", err)
		}
		stateHome = filepath.Join(homeDir, ".local", "state")
	}
	return stateHome, nil
}

var authCmd = &cli.Command{
	Name:  "auth",
	Usage: "authentication utilities",
	Commands: []*cli.Command{
		authHashCmd,
	},
}

// authHashCmd prints the hash of an API key. It prompts on stderr, so scripts capture only the hash, and also takes
// piped input without a final newline.
var authHashCmd = &cli.Command{
	Name:  "hash",
	Usage: "generate bcrypt hash for an API key",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  flagKey,
			Usage: "API key to hash (insecure, prefer interactive prompt)",
		},
	},
	Action: func(ctx context.Context, cmd *cli.Command) error {
		key := cmd.String(flagKey)

		if key == "" {
			// Interactive prompt
			fmt.Fprint(os.Stderr, "Enter API key: ")
			keyBytes, err := term.ReadPassword(syscall.Stdin)
			fmt.Fprintln(os.Stderr)
			if err != nil {
				// Fallback for non-terminal
				reader := bufio.NewReader(os.Stdin)
				line, err := reader.ReadString('\n')
				if err != nil && (!errors.Is(err, io.EOF) || line == "") {
					return cli.Exit(fmt.Errorf("failed to read key: %w", err), 1)
				}
				key = strings.TrimSpace(line)
			} else {
				key = string(keyBytes)
			}
		}

		if key == "" {
			return cli.Exit(errors.New("API key cannot be empty"), 1)
		}

		hash, err := auth.HashKey(key)
		if err != nil {
			return cli.Exit(fmt.Errorf("failed to hash key: %w", err), 1)
		}

		fmt.Println(string(hash))
		return nil
	},
}

// sandboxCmd runs a step of a job in the step sandbox, see engine.RunSandbox.
var sandboxCmd = &cli.Command{
	Name:            engine.SandboxCommand,
	Hidden:          true,
	SkipFlagParsing: true,
	Action: func(_ context.Context, cmd *cli.Command) error {
		return cli.Exit(engine.RunSandbox(cmd.Args().Slice()), 126)
	},
}

// lockDir keeps other yafe daemons from using dir until the returned file is closed. A second daemon would fail the
// first one's running jobs as interrupted and take its socket.
func lockDir(dir string) (*os.File, error) {
	//gosec:disable G304 -- The lock file is in yafe's own directory
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDONLY, 0600)
	if err != nil {
		return nil, fmt.Errorf("opening lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil { //nolint:gosec
		_ = f.Close()
		return nil, fmt.Errorf("another yafe daemon uses %s: %w", dir, err)
	}
	return f, nil
}

// parseInputs parses the key=value pairs of the input flag.
func parseInputs(cmd *cli.Command) (map[string]string, error) {
	inputs := make(map[string]string)
	for _, pair := range cmd.StringSlice(flagInput) {
		key, value, found := strings.Cut(pair, "=")
		if !found {
			return nil, fmt.Errorf("invalid input format %q, expected key=value", pair)
		}
		inputs[key] = value
	}
	return inputs, nil
}

// printJSON prints v as indented JSON, the output of --raw.
func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return cli.Exit(fmt.Errorf("failed to encode output: %w", err), 1)
	}
	return nil
}
