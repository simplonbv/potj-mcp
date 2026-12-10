package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lmittmann/tint"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/urfave/cli/v3"
	"go.opentelemetry.io/otel"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/health"
	"promptsonthejob.nl/mcp/internal/logging"
	"promptsonthejob.nl/mcp/internal/mcpserver"
	"promptsonthejob.nl/mcp/internal/metrics"
	"promptsonthejob.nl/mcp/internal/model"
	"promptsonthejob.nl/mcp/internal/skills"
)

const wellKnownProtectedResourcePath = "/.well-known/oauth-protected-resource"

func isPostgresUrl(ctx context.Context, c *cli.Command, s string) error {
	u, err := url.Parse(s)
	if err != nil {
		return err
	}
	if u.Scheme != "postgresql" {
		return errors.New("URL must use postgresql scheme")
	}
	return nil
}

func isHttpUrl(ctx context.Context, c *cli.Command, s string) error {
	u, err := url.Parse(s)
	if err != nil {
		return err
	}
	if !u.IsAbs() {
		return errors.New("URL must be absolute")
	}
	return nil
}

// newLogger logs readable, colored text to a terminal and one JSON object per
// line otherwise, as in a container. Messages about a request have its details.
func newLogger(w *os.File) *slog.Logger {
	if fi, err := w.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		return slog.New(logging.NewHandler(tint.NewTextHandler(w, &tint.Options{TimeFormat: time.TimeOnly})))
	}
	return slog.New(logging.NewHandler(slog.NewJSONHandler(w, nil)))
}

func main() {
	// Not stdout: that is the MCP stream of the stdio transport.
	logger := newLogger(os.Stderr)
	// Also for packages that log with slog's (or log's) default logger.
	slog.SetDefault(logger)

	cmd := &cli.Command{
		Name:                   "Prompts on the Job MCP server",
		UseShortOptionHandling: true,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "dsn",
				Aliases: []string{"d"},
				Value:   "postgresql:///",
				Sources: cli.EnvVars("DSN"),
				Action:  isPostgresUrl,
			},
			&cli.StringFlag{
				Name:    "audience",
				Value:   "prompt-gallery-api",
				Sources: cli.EnvVars("AUDIENCE"),
			},
			&cli.StringFlag{
				Name:    "issuer",
				Value:   "https://login.simplon.biz",
				Sources: cli.EnvVars("ISSUER"),
				Action:  isHttpUrl,
			},
			&cli.StringFlag{
				Name:    "url",
				Usage:   "Public URL for the server",
				Value:   "https://mcp.promptsonthejob.nl/",
				Sources: cli.EnvVars("URL"),
				Action:  isHttpUrl,
			},
			&cli.StringFlag{
				Name:    "web-url",
				Usage:   "Public URL of the web platform, for links to prompts",
				Value:   "https://www.promptsonthejob.nl/",
				Sources: cli.EnvVars("WEB_URL"),
				Action:  isHttpUrl,
			},
			&cli.StringFlag{
				Name:    "transport",
				Aliases: []string{"t"},
				Value:   "stdio",
				Sources: cli.EnvVars("TRANSPORT"),
				Config: cli.StringConfig{
					TrimSpace: true,
				},
				Action: func(ctx context.Context, c *cli.Command, s string) error {
					if s != "sse" && s != "stdio" {
						return errors.New("transport must be sse or stdio")
					}
					return nil
				},
			},
			&cli.StringFlag{
				Name:    "organization",
				Aliases: []string{"o"},
				Usage:   "Organization (hub slug) whose prompts the stdio transport serves",
				Sources: cli.EnvVars("ORGANIZATION"),
				Config: cli.StringConfig{
					TrimSpace: true,
				},
			},
			&cli.StringFlag{
				Name:    "embedding-url",
				Usage:   "Base URL of the embedding server; without one a search only looks at words",
				Sources: cli.EnvVars("PROMPTS_EMBEDDING_URL"),
				Config: cli.StringConfig{
					TrimSpace: true,
				},
				Action: func(ctx context.Context, c *cli.Command, s string) error {
					if s == "" {
						return nil
					}
					return isHttpUrl(ctx, c, s)
				},
			},
			&cli.Uint32Flag{
				Name:    "port",
				Aliases: []string{"p"},
				Value:   8000,
				Sources: cli.EnvVars("PORT"),
			},
			&cli.Uint32Flag{
				Name:    "metrics-port",
				Usage:   "Port for /metrics, only used by the sse transport; 0 turns metrics off",
				Value:   9464,
				Sources: cli.EnvVars("METRICS_PORT"),
			},
			&cli.StringFlag{
				Name:    "skills-dir",
				Usage:   "Directory with the skills to serve; there are none if it does not exist",
				Value:   "/data/skills",
				Sources: cli.EnvVars("SKILLS_DIR"),
			},
			&cli.DurationFlag{
				Name:    "skills-ttl",
				Usage:   "How long clients can cache skills, such as 5m; 0 turns caching off",
				Value:   time.Hour,
				Sources: cli.EnvVars("SKILLS_TTL"),
				Action: func(ctx context.Context, c *cli.Command, d time.Duration) error {
					if d < 0 {
						return errors.New("skills-ttl must not be negative")
					}
					return nil
				},
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.String("transport") == "stdio" {
				return runStdio(ctx, cmd, logger)
			}
			return runHTTP(ctx, cmd, logger)
		},
	}

	if err := cmd.Run(context.Background(), os.Args); err != nil {
		logger.Error("exiting", "error", err)
		os.Exit(1)
	}
}

// newEmbedder returns nil if no embedding server is configured.
func newEmbedder(cmd *cli.Command) embeddings.Embedder {
	if url := cmd.String("embedding-url"); url != "" {
		return embeddings.NewClient(url)
	}
	return nil
}

// loadSkills returns the skills to serve. An invalid skill is an error.
func loadSkills(cmd *cli.Command, logger *slog.Logger) ([]*skills.Skill, error) {
	dir := cmd.String("skills-dir")
	catalog, err := skills.Load(os.DirFS(dir))
	if err != nil {
		return nil, fmt.Errorf("can not load skills: %w", err)
	}
	logger.Info("loaded skills", "directory", dir, "count", len(catalog))
	return catalog, nil
}

// runStdio serves one trusted local client. It has no token, so it gets all
// scopes and the organization from the --organization flag.
func runStdio(ctx context.Context, cmd *cli.Command, logger *slog.Logger) error {
	organization := cmd.String("organization")
	if !auth.ValidOrganization(organization) {
		return errors.New("the stdio transport needs a valid --organization (ORGANIZATION)")
	}
	catalog, err := loadSkills(cmd, logger)
	if err != nil {
		return err
	}
	pool, err := model.Connect(ctx, cmd.String("dsn"))
	if err != nil {
		return fmt.Errorf("can not connect to database: %w", err)
	}
	defer pool.Close()
	server := mcpserver.NewMCPServer(logger, model.NewPostgresPromptRepository(pool), newEmbedder(cmd), cmd.String("web-url"), catalog, cmd.Duration("skills-ttl"))
	ctx = auth.WithStdioOrganization(auth.WithStdioScopes(ctx), organization)
	return server.Run(ctx, &mcp.StdioTransport{})
}

// runHTTP serves the Streamable HTTP transport with bearer authentication,
// plus the unauthenticated probe endpoints /healthz and /readyz. The metrics
// have their own port, because everything on the main port is public.
func runHTTP(ctx context.Context, cmd *cli.Command, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	catalog, err := loadSkills(cmd, logger)
	if err != nil {
		return err
	}

	port, metricsPort := cmd.Uint32("port"), cmd.Uint32("metrics-port")
	var metricsServer *http.Server
	if metricsPort != 0 {
		if metricsPort == port {
			return errors.New("--metrics-port (METRICS_PORT) must differ from --port (PORT)")
		}
		provider, handler, err := metrics.New()
		if err != nil {
			return fmt.Errorf("can not initialize metrics: %w", err)
		}
		// Before anything that creates a metric.
		otel.SetMeterProvider(provider)
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", handler)
		metricsServer = newHTTPServer(metricsPort, mux)
	}

	// Do not require the database at startup: /readyz reports it, so a
	// database outage takes pods out of service instead of crash-looping them.
	pool, err := model.NewPool(ctx, cmd.String("dsn"))
	if err != nil {
		return fmt.Errorf("invalid database configuration: %w", err)
	}
	defer pool.Close()
	pingCtx, cancel := context.WithTimeout(ctx, health.PingTimeout)
	if err := pool.Ping(pingCtx); err != nil {
		logger.Warn("database not reachable at startup", "error", err)
	}
	cancel()
	server := mcpserver.NewMCPServer(logger, model.NewPostgresPromptRepository(pool), newEmbedder(cmd), cmd.String("web-url"), catalog, cmd.Duration("skills-ttl"))

	issuer := cmd.String("issuer")
	baseUrl := cmd.String("url")
	audience := cmd.String("audience")
	bu, _ := strings.CutSuffix(baseUrl, "/")
	mcpUrl := fmt.Sprintf("%s/mcp", bu)
	wellKnownProtectedResourceUrl := bu + wellKnownProtectedResourcePath

	// TLS to the issuer uses Go's default roots: on Linux these honour
	// SSL_CERT_FILE / SSL_CERT_DIR, which is how a custom CA is added.
	jwksUrl, err := auth.DiscoverJWKSURL(ctx, issuer)
	if err != nil {
		return fmt.Errorf("can not retrieve issuer metadata: %w", err)
	}

	validator, err := auth.NewValidator(ctx, issuer, jwksUrl, audience)
	if err != nil {
		return fmt.Errorf("can not initialize authentication: %w", err)
	}

	metadata := &oauthex.ProtectedResourceMetadata{
		Resource:               mcpUrl,
		ScopesSupported:        auth.AllScopes,
		AuthorizationServers:   []string{issuer},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "Prompts on the Job",
		ResourceDocumentation:  "https://www.promptsonthejob.nl/",
	}

	mux := http.NewServeMux()
	mux.Handle("GET /healthz", health.Liveness())
	mux.Handle("GET /readyz", health.Readiness(logger, pool))
	mux.Handle(wellKnownProtectedResourcePath, sdkauth.ProtectedResourceMetadataHandler(metadata))

	mux.Handle("/mcp", validator.Protect(wellKnownProtectedResourceUrl, mcpserver.NewHTTPHandler(server)))

	httpServer := newHTTPServer(port, logging.Middleware(mux))
	errs := make(chan error, 2)
	go func() {
		logger.Info("listening", "port", port, "url", mcpUrl)
		errs <- httpServer.ListenAndServe()
	}()
	if metricsServer != nil {
		go func() {
			logger.Info("metrics available", "port", metricsPort)
			errs <- metricsServer.ListenAndServe()
		}()
	}

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = httpServer.Shutdown(shutdownCtx)
	// Last, so the final requests can still be scraped.
	if metricsServer != nil {
		err = errors.Join(err, metricsServer.Shutdown(shutdownCtx))
	}
	return err
}

func newHTTPServer(port uint32, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
}
