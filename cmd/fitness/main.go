package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jaymart1983/fitness/internal/domain"
	"github.com/jaymart1983/fitness/web"
	"github.com/jaymart1983/homelab-ops/platform/pkg/aithread"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/chat"
	"github.com/jaymart1983/homelab-ops/platform/pkg/comms"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/db"
	"github.com/jaymart1983/homelab-ops/platform/pkg/jobs"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/media"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
	"github.com/jaymart1983/homelab-ops/platform/pkg/rtc"
	"github.com/jaymart1983/homelab-ops/platform/pkg/server"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx := context.Background()

	cfg, err := config.LoadFromEnv()
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}
	// Platform auth.users enforces CHECK (role IN ('admin', 'member')) across all apps.
	// Keep auth.users.role strictly in {'admin', 'member'} (defaulting new users to "member")
	// while fitness.profiles.role holds granular Fitness RBAC roles (defaulting non-admins to "client").
	if cfg.DefaultUserRole != domain.RoleAdmin {
		cfg.DefaultUserRole = "member"
	}
	// Enable Fitness profile fields (phone, address, about_me, timezone) by default.
	if os.Getenv("AUTH_PROFILE_FIELDS") == "" && !cfg.ProfileFields.AnyOptional() {
		cfg.ProfileFields = config.ProfileFields{
			Phone:    true,
			Address:  true,
			AboutMe:  true,
			Timezone: true,
		}
	}

	var authStore auth.Store
	var mcpStore mcp.Store
	var pool *pgxpool.Pool
	if cfg.DatabaseURL != "" {
		pool, err = db.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			logger.Error("failed to open database", "err", err)
			os.Exit(1)
		}
		defer pool.Close()
		authStore = auth.NewPostgresStore(pool)
		mcpStore = mcp.NewPostgresStore(pool)
	} else {
		logger.Warn("DATABASE_URL unset; running with ephemeral in-memory auth/mcp store")
		authStore = auth.NewMemoryStore()
		mcpStore = mcp.NewMemoryStore()
	}

	authSvc := auth.NewService(cfg, authStore, nil)
	mcpSrv := mcp.NewServer(cfg, mcpStore, authSvc, authStore)
	mcpSrv.SetServerInfo(mcp.ServerInfo{
		Name:        cfg.AppSlug,
		Title:       cfg.AppName,
		Version:     "0.11.0",
		Description: "Personal training coaching workspace for workouts, programs, schedules, equipment, and omnichannel client messaging.",
	})

	mux := http.NewServeMux()
	authMux := http.NewServeMux()
	authSvc.RegisterRoutes(authMux)
	mcpSrv.RegisterRoutes(mux)

	broker := sse.NewBroker()
	broker.RegisterRoutes(mux, authSvc)

	var aiProvider aithread.Provider = &aithread.EchoProvider{}
	if cfg.GeminiAPIKey != "" {
		aiProvider = aithread.NewGeminiProvider(cfg.GeminiAPIKey, cfg.GeminiModel)
	}
	aiSvc := aithread.NewService(aiProvider, broker, "You are the coaching AI assistant for Fitness. Help trainers evaluate form, build programs from available client equipment, and draft encouraging client messages.")
	aiSvc.RegisterRoutes(mux, authSvc)

	notifySvc := notify.NewService(broker, cfg.VAPIDPublicKey)
	notifySvc.RegisterRoutes(mux, authSvc)

	sched := jobs.NewScheduler(logger)
	sched.RegisterRoutes(mux, authSvc)

	mediaStore, err := media.NewStore(cfg, cfg.MediaDir, 150<<20)
	if err != nil {
		logger.Error("failed to initialize media store", "err", err)
		os.Exit(1)
	}
	mediaStore.RegisterRoutes(mux, authSvc)

	chatSvc := chat.NewService(broker)
	chatSvc.RegisterRoutes(mux, authSvc)

	commsSvc := comms.NewService(cfg, logger)
	commsSvc.RegisterRoutes(mux, authSvc)

	// Deliver transactional email verification links/codes, password-reset emails,
	// email OTPs, and invite links via the live Telnyx comms service.
	authSvc.SetEmailSender(func(ctx context.Context, to, subject, body string) error {
		_, err := commsSvc.Send(ctx, comms.OutboundMessage{
			Channel: comms.ChannelEmail,
			To:      to,
			Subject: subject,
			Body:    body,
		})
		return err
	})

	// Deliver transactional SMS OTP verification codes via the live Telnyx comms service.
	authSvc.SetSMSSender(func(ctx context.Context, to, body string) error {
		_, err := commsSvc.Send(ctx, comms.OutboundMessage{
			Channel: comms.ChannelSMS,
			To:      to,
			Body:    body,
		})
		return err
	})

	rtcSvc := rtc.NewService(cfg, broker)
	rtcSvc.RegisterRoutes(mux, authSvc)

	// Register Fitness domain routes, AI workflows, reminder jobs, and MCP tools.
	svc := domain.Register(mux, domain.Dependencies{
		Config:    cfg,
		DB:        pool,
		Auth:      authSvc,
		MCP:       mcpSrv,
		Media:     mediaStore,
		Chat:      chatSvc,
		Comms:     commsSvc,
		RTC:       rtcSvc,
		Notify:    notifySvc,
		Scheduler: sched,
		Logger:    logger,
	})
	svc.MountProtectedAuthRoutes(mux, authMux)

	sched.Start(ctx)

	if err := server.ListenAndServe(ctx, server.Options{
		Config: cfg,
		Mux:    mux,
		WebFS:  web.StaticFS(),
		Logger: logger,
	}); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}
