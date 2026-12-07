package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/pardot/oidc/discovery"
	"github.com/urfave/cli/v3"
	"promptsonthejob.nl/mcp/internal/auth"
	"promptsonthejob.nl/mcp/internal/embeddings"
	"promptsonthejob.nl/mcp/internal/health"
	"promptsonthejob.nl/mcp/internal/mcpserver"
	"promptsonthejob.nl/mcp/internal/model"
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

func main() {
	// Not stdout: that is the MCP stream of the stdio transport.
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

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
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.String("transport") == "stdio" {
				return runStdio(ctx, cmd, logger)
			}
			return runHTTP(ctx, cmd, logger)
		},
	}

	if err := cmd.Run(context.Background(), os.Args); err != nil {
		log.Fatal(err)
	}
}

// newEmbedder returns nil if no embedding server is configured.
func newEmbedder(cmd *cli.Command) embeddings.Embedder {
	if url := cmd.String("embedding-url"); url != "" {
		return embeddings.NewClient(url)
	}
	return nil
}

// runStdio serves one trusted local client. It has no token, so it gets all
// scopes and the organization from the --organization flag.
func runStdio(ctx context.Context, cmd *cli.Command, logger *slog.Logger) error {
	organization := cmd.String("organization")
	if !auth.ValidOrganization(organization) {
		return errors.New("the stdio transport needs a valid --organization (ORGANIZATION)")
	}
	pool, err := model.Connect(ctx, cmd.String("dsn"))
	if err != nil {
		return fmt.Errorf("can not connect to database: %w", err)
	}
	defer pool.Close()
	server := mcpserver.NewMCPServer(logger, model.NewPostgresPromptRepository(pool), newEmbedder(cmd))
	ctx = auth.WithStdioOrganization(auth.WithStdioScopes(ctx), organization)
	return server.Run(ctx, &mcp.StdioTransport{})
}

// runHTTP serves the Streamable HTTP transport with bearer authentication,
// plus the unauthenticated probe endpoints /healthz and /readyz.
func runHTTP(ctx context.Context, cmd *cli.Command, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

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
	server := mcpserver.NewMCPServer(logger, model.NewPostgresPromptRepository(pool), newEmbedder(cmd))

	issuer := cmd.String("issuer")
	baseUrl := cmd.String("url")
	audience := cmd.String("audience")
	bu, _ := strings.CutSuffix(baseUrl, "/")
	mcpUrl := fmt.Sprintf("%s/mcp", bu)
	wellKnownProtectedResourceUrl := bu + wellKnownProtectedResourcePath

	// TLS to the issuer uses Go's default roots: on Linux these honour
	// SSL_CERT_FILE / SSL_CERT_DIR, which is how a custom CA is added.
	clnt, err := discovery.NewClient(ctx, issuer)
	if err != nil {
		return fmt.Errorf("can not retrieve issuer metadata: %w", err)
	}

	validator, err := auth.NewValidator(ctx, issuer, clnt.Metadata().JWKSURI, audience)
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

	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return server
	}, nil)
	mux.Handle("/mcp", validator.Protect(wellKnownProtectedResourceUrl, mcpHandler))

	port := cmd.Uint32("port")
	httpServer := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errs := make(chan error, 1)
	go func() {
		log.Printf("Listening on port %d", port)
		log.Printf("MCP service available at %s", mcpUrl)
		errs <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	}
	log.Print("Shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
