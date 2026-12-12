package api

import (
	"errors"
	"path"
	"strings"
	"time"

	"sni-gateway/internal/catalogcache"
	"sni-gateway/internal/config"
	"sni-gateway/internal/gateway"
	"sni-gateway/internal/services"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/valyala/fasthttp"
)

type Server struct {
	catalog *catalogcache.Cache
	monitor *services.ExitMonitor
	app     *fiber.App
	exits   *ExitHandler
	rules   *RuleHandler
	subs    *SubscriptionHandler
	publish *PublishHandler
	login   *LoginHandler
	cfg     *config.Config
	ingress *gateway.Server
	access  *AccessHandler
}

func NewServer(cfg *config.Config, exitMgr *services.ExitManager, subMgr *services.SubscriptionManager, cfgGen services.Publisher, ingress *gateway.Server, access *AccessHandler) *Server {
	app := fiber.New(fiber.Config{
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			status := fiber.StatusInternalServerError
			var httpErr *fiber.Error
			if errors.As(err, &httpErr) {
				status = httpErr.Code
			}
			return c.Status(status).JSON(fiber.Map{
				"error": err.Error(),
			})
		},
	})

	app.Use(recover.New())
	app.Use(logger.New())
	app.Use(cors.New(cors.Config{
		AllowOrigins: "*",
		AllowHeaders: "Origin, Content-Type, Accept, Authorization, X-Confirm-Subscription-SHA256",
		AllowMethods: "GET,POST,PUT,DELETE,OPTIONS",
	}))

	s := &Server{
		app:     app,
		catalog: catalogcache.New(nil),
		exits:   NewExitHandler(exitMgr, cfgGen),
		rules:   NewRuleHandler(cfgGen),
		subs:    NewSubscriptionHandler(subMgr, cfgGen),
		publish: NewPublishHandler(cfgGen),
		login:   NewLoginHandler(cfg.JWTSecret, cfg.AdminUsername, cfg.AdminPassword),
		cfg:     cfg,
		ingress: ingress,
		access:  access,
	}

	s.registerRoutes()
	return s
}

func (s *Server) registerRoutes() {
	// Health check (public)
	s.app.Get("/health", func(c *fiber.Ctx) error {
		return c.SendString("ok")
	})

	s.app.Get("/ready", func(c *fiber.Ctx) error {
		if s.ingress == nil || !s.ingress.Ready() {
			return c.SendStatus(503)
		}
		return c.SendString("ok")
	})

	// Auth endpoint (public)
	s.app.Post("/api/auth/login", s.login.Login)

	// All other /api routes require a valid JWT
	api := s.app.Group("/api", AuthMiddleware(s.cfg.JWTSecret))

	// Stats
	api.Get("/stats", s.dashboardStats)
	api.Get("/metrics", s.metrics)
	if s.access != nil {
		s.access.register(api)
	}

	// Rules
	api.Get("/rules", s.rules.List)
	api.Get("/rule-folders", listRuleFolders)
	api.Post("/rule-folders", createRuleFolder)
	api.Put("/rule-folders/:id", updateRuleFolder)
	api.Delete("/rule-folders/:id", deleteRuleFolder)
	api.Post("/rules", s.rules.Create)
	api.Post("/rules/test", s.rules.Test)
	api.Post("/rules/bulk", s.rules.CreateBulk)
	api.Put("/rules/:id", s.rules.Update)
	api.Delete("/rules/:id", s.rules.Delete)

	// Subscriptions
	api.Get("/subscriptions", s.subs.List)
	api.Post("/subscriptions", s.subs.Create)
	api.Put("/subscriptions/:id", s.subs.Update)
	api.Delete("/subscriptions/:id", s.subs.Delete)
	api.Post("/subscriptions/:id/sync", s.subs.Sync)

	// Exits
	api.Get("/providers", s.cacheCatalog("providers", listVPNProviders))
	api.Get("/providers/locations", s.cacheCatalog("locations", listVPNLocations))
	api.Get("/providers/servers", s.cacheCatalog("servers", searchVPNServers))
	api.Get("/exits", s.exits.List)
	api.Post("/exits", s.exits.Create)
	api.Post("/exits/stop-all", s.exits.StopAll)
	api.Put("/exits/:id", s.exits.Update)
	api.Delete("/exits/:id", s.exits.Delete)
	api.Post("/exits/:id/start", s.exits.Start)
	api.Post("/exits/:id/stop", s.exits.Stop)
	api.Post("/exits/:id/restart", s.exits.Restart)
	api.Post("/exits/:id/test", s.exits.Test)
	api.Get("/exits/:id/config", s.exits.Config)
	api.Get("/exits/:id/logs", s.exits.Logs)
	api.Get("/exits/:id/status", s.exits.Status)

	// Publish
	api.Get("/publish/status", s.publish.Status)
	api.Post("/publish/preview", s.publish.Preview)
	api.Post("/publish/validate", s.publish.Validate)
	api.Post("/publish/apply", s.publish.Apply)
	api.Post("/publish/rollback", s.publish.Rollback)
	api.Get("/publish/revisions", s.publish.Revisions)
	api.Get("/publish/history", s.publish.History)

	// Fiber v2's Static rewrites a file URL with a trailing slash. fasthttp
	// treats that as a directory, so serve the normalized URL unchanged.
	public := &fasthttp.FS{Root: "public", IndexNames: []string{"index.html"}}
	servePublic := public.NewRequestHandler()
	s.app.Get("/*", func(c *fiber.Ctx) error {
		p := c.Path()
		if p == "/api" || strings.HasPrefix(p, "/api/") {
			return fiber.ErrNotFound
		}
		// Only client-side navigation may fall back to the HTML shell.
		// A missing module must remain a 404, never a successful HTML page.
		if p == "/assets" || strings.HasPrefix(p, "/assets/") || path.Ext(p) != "" {
			if p == "/index.html" {
				c.Set(fiber.HeaderCacheControl, "no-store")
			}
			servePublic(c.Context())
			return nil
		}
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.SendFile("./public/index.html")
	})
}

func (s *Server) Listen(addr string) error {
	return s.app.Listen(addr)
}

func (s *Server) Shutdown() error { return s.app.ShutdownWithTimeout(15 * time.Second) }
