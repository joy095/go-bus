package router

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/bus-tracker/api/internal/config"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/platform/auth"
	"github.com/bus-tracker/api/internal/platform/metrics"
	"github.com/bus-tracker/api/internal/platform/ratelimit"
	"github.com/bus-tracker/api/internal/transport/http/handler"
	"github.com/bus-tracker/api/internal/transport/http/middleware"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Handlers struct {
	Health       *handler.HealthHandler
	Auth         *handler.AuthHandler
	Catalog      *handler.CatalogHandler
	VoteLocation *handler.VoteLocationHandler
	Admin        *handler.AdminHandler
	WS           *handler.WSHandler
}

func New(
	cfg config.Config,
	jwtMgr *auth.JWTManager,
	limiter ratelimit.Limiter,
	m *metrics.Registry,
	promGatherer prometheus.Gatherer,
	log *slog.Logger,
	h Handlers,
) (*gin.Engine, error) {
	if cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.TestMode)
	}

	r := gin.New()

	// Explicitly configure Gin trusted proxies; nil disables X-Forwarded-For trust completely.
	if err := r.SetTrustedProxies(cfg.HTTP.TrustedProxies); err != nil {
		return nil, fmt.Errorf("configure trusted proxies: %w", err)
	}

	r.Use(
		middleware.RequestID(),
		middleware.RequestLoggerAndRecovery(log, m),
		middleware.SecurityHeaders(cfg.IsProduction()),
		middleware.StrictCORS(cfg.HTTP.CORSAllowedOrigins),
		middleware.BodyLimit(cfg.HTTP.MaxBodyBytes),
	)

	// Probes & Metrics
	r.GET("/healthz", h.Health.Healthz)
	r.GET("/readyz", h.Health.Readyz)
	r.GET("/metrics", gin.WrapH(promhttp.HandlerFor(promGatherer, promhttp.HandlerOpts{})))

	// Rate limit policies matching spec defaults
	rl := func(rules ...middleware.RateLimitRule) gin.HandlerFunc {
		return middleware.RateLimit(limiter, m, rules...)
	}

	polRegisterIP := ratelimit.PerDuration("device_register_ip", 10, time.Hour)
	polRefreshIP := ratelimit.PerDuration("auth_refresh_ip", 30, time.Hour)
	polOAuthIP := ratelimit.PerDuration("oauth_ip", 20, time.Hour)
	polPublicReadIP := ratelimit.PerDuration("public_read_ip", 120, time.Minute)
	polVoteDev := ratelimit.PerDuration("vote_device", 30, time.Hour)
	polVoteIP := ratelimit.PerDuration("vote_ip", 100, time.Hour)
	polFlagDev := ratelimit.PerDuration("flag_device", 20, time.Hour)
	polFlagIP := ratelimit.PerDuration("flag_ip", 60, time.Hour)
	polCreateUser := ratelimit.PerDuration("create_catalog_user", 5, 24*time.Hour)
	polUpdateUser := ratelimit.PerDuration("update_catalog_user", 20, time.Hour)
	polLocDev := ratelimit.PerDuration("location_device", 1, 3*time.Second)
	polWSConnectIP := ratelimit.PerDuration("ws_connect_ip", 20, time.Minute)
	polDeleteMe := ratelimit.PerDuration("delete_me", 5, time.Hour)

	requireDevice := middleware.RequireRoles(jwtMgr, user.RoleAnonymousDevice)
	requireAttested := middleware.RequireAttestedDevice(cfg.Auth.RequireAttestation)
	requireVerified := middleware.RequireRoles(jwtMgr, user.RoleVerifiedUser, user.RoleModerator, user.RoleAdmin)
	requireMod := middleware.RequireRoles(jwtMgr, user.RoleModerator, user.RoleAdmin)
	requireAnyAuth := middleware.RequireRoles(jwtMgr, user.RoleAnonymousDevice, user.RoleVerifiedUser, user.RoleModerator, user.RoleAdmin)

	v1 := r.Group("/v1")
	{
		// Identity & Auth
		v1.POST("/devices/register",
			rl(middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polRegisterIP}),
			h.Auth.RegisterDevice,
		)
		v1.POST("/auth/refresh",
			rl(middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polRefreshIP}),
			h.Auth.RefreshToken,
		)
		v1.GET("/auth/oauth/:provider/start",
			rl(middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polOAuthIP}),
			h.Auth.OAuthStart,
		)
		v1.POST("/auth/oauth/:provider/callback",
			rl(middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polOAuthIP}),
			h.Auth.OAuthCallback,
		)
		v1.DELETE("/me",
			requireAnyAuth,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeSubject, Policy: polDeleteMe}),
			h.Auth.DeleteMe,
		)

		// Public read endpoints
		pub := v1.Group("", rl(middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polPublicReadIP}))
		{
			pub.GET("/routes", h.Catalog.ListRoutes)
			pub.GET("/routes/:id", middleware.OptionalAuth(jwtMgr), h.Catalog.GetRoute)
			pub.GET("/routes/:id/buses", h.Catalog.ListBusesByRoute)
			pub.GET("/buses/:id", h.Catalog.GetBus)
		}

		// Verified user catalog mutations (ownership enforced in service layer)
		v1.POST("/routes",
			requireVerified,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeUser, Policy: polCreateUser}),
			h.Catalog.CreateRoute,
		)
		v1.PATCH("/routes/:id",
			requireVerified,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeUser, Policy: polUpdateUser}),
			h.Catalog.UpdateRoute,
		)
		v1.POST("/routes/:id/stops",
			requireVerified,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeUser, Policy: polCreateUser}),
			h.Catalog.AddStop,
		)
		v1.PATCH("/stops/:id",
			requireVerified,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeUser, Policy: polUpdateUser}),
			h.Catalog.UpdateStop,
		)
		v1.POST("/routes/:id/buses",
			requireVerified,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeUser, Policy: polCreateUser}),
			h.Catalog.CreateBus,
		)
		v1.PATCH("/buses/:id",
			requireVerified,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeUser, Policy: polUpdateUser}),
			h.Catalog.UpdateBus,
		)

		// Anonymous device actions (voting, flagging, live location reporting)
		v1.POST("/votes",
			requireDevice,
			requireAttested,
			rl(
				middleware.RateLimitRule{Scope: middleware.ScopeDevice, Policy: polVoteDev},
				middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polVoteIP},
			),
			h.VoteLocation.CastVote,
		)
		v1.POST("/flags",
			requireDevice,
			requireAttested,
			rl(
				middleware.RateLimitRule{Scope: middleware.ScopeDevice, Policy: polFlagDev},
				middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polFlagIP},
			),
			h.VoteLocation.CreateFlag,
		)
		v1.POST("/buses/:id/locations",
			requireDevice,
			requireAttested,
			rl(middleware.RateLimitRule{Scope: middleware.ScopeDevice, Policy: polLocDev}),
			h.VoteLocation.SubmitLocation,
		)

		// WebSocket ticket & upgrade
		v1.POST("/ws/ticket",
			middleware.OptionalAuth(jwtMgr),
			rl(middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polWSConnectIP}),
			h.WS.IssueTicket,
		)
		v1.GET("/ws",
			rl(middleware.RateLimitRule{Scope: middleware.ScopeIP, Policy: polWSConnectIP}),
			h.WS.Upgrade,
		)

		// Moderator & Admin endpoints
		admin := v1.Group("/admin", requireMod)
		{
			admin.POST("/moderation/:type/:id/approve", h.Admin.ApproveItem)
			admin.POST("/moderation/:type/:id/reject", h.Admin.RejectItem)
			admin.DELETE("/:type/:id", h.Admin.SoftDeleteItem)
			admin.POST("/devices/:id/ban", h.Admin.BanDevice)
			admin.DELETE("/devices/:id/ban", h.Admin.UnbanDevice)
			admin.POST("/users/:id/ban", h.Admin.BanUser)
			admin.DELETE("/users/:id/ban", h.Admin.UnbanUser)
			admin.POST("/buses/:id/quarantine", h.Admin.QuarantineBus)
			admin.DELETE("/buses/:id/quarantine", h.Admin.UnquarantineBus)
			admin.GET("/stats/rejected-reports", h.Admin.RejectedReportStats)
			admin.GET("/flags", h.Admin.ListFlags)
			admin.PATCH("/flags/:id", h.Admin.ResolveFlag)
			admin.GET("/audit-logs", h.Admin.ListAuditLogs)
		}
	}

	return r, nil
}