// OmegaForm — سامانه برگزاری آزمون آنلاین
//
// این فایل نقطه شروع برنامه است: خواندن تنظیمات، اتصال به دیتابیس،
// اجرای مهاجرت‌ها، ساخت روتر و اجرای سرور با خاموشی نرم.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/misiim/omegaform/internal/config"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/httpx"
	"github.com/misiim/omegaform/web"
)

var version = "0.1.0-dev"

func main() {
	showVersion := flag.Bool("version", false, "نمایش نسخه")
	migrateOnly := flag.Bool("migrate", false, "فقط اجرای مهاجرت‌ها و خروج")
	flag.Parse()

	if *showVersion {
		fmt.Println("omegaform", version)
		return
	}

	log := newLogger()
	if err := run(log, *migrateOnly); err != nil {
		log.Error("شروع ناموفق", "err", err)
		os.Exit(1)
	}
}

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	if os.Getenv("APP_ENV") == "development" {
		level = slog.LevelDebug
	}
	var h slog.Handler
	if os.Getenv("LOG_FORMAT") == "text" || os.Getenv("APP_ENV") == "development" {
		h = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	} else {
		h = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	}
	return slog.New(h)
}

func run(log *slog.Logger, migrateOnly bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(cfg.DatabaseURL, cfg.DBMaxOpen, cfg.DBMaxIdle, cfg.DBSetRole)
	if err != nil {
		return err
	}
	defer database.Close()

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := database.Ping(pingCtx); err != nil {
		return fmt.Errorf("اتصال به دیتابیس برقرار نشد: %w", err)
	}
	log.Info("اتصال به دیتابیس برقرار شد")

	migCtx, migCancel := context.WithTimeout(ctx, 5*time.Minute)
	if err := database.Migrate(migCtx, log); err != nil {
		migCancel()
		return err
	}
	if cfg.AutoRoles {
		// فقط در توسعه. در production نصب‌کننده نقش‌ها را با کاربر postgres می‌سازد،
		// چون کاربر اپ عمداً مجوز CREATE ROLE ندارد.
		if err := database.EnsureRoles(migCtx); err != nil {
			log.Warn("تنظیم نقش‌های دیتابیس انجام نشد", "err", err,
				"hint", "با کاربر postgres یک‌بار بسازید یا AUTO_ROLES=false بگذارید")
		}
	}
	migCancel()
	log.Info("ساختار دیتابیس به‌روز است")

	if migrateOnly {
		return nil
	}

	m := httpx.NewMetrics()
	m.Pool = func() (int, int, int, int, int64) {
		s := database.Stats()
		return s.Open, s.InUse, s.Idle, s.MaxOpen, s.WaitN
	}

	renderer := web.NewRenderer()
	srv := newServer(cfg, log, database, renderer, m)

	errCh := make(chan error, 1)
	go func() {
		log.Info("سرور شروع شد", "addr", cfg.Addr, "env", cfg.Env, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("سیگنال خاموشی دریافت شد")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("خاموشی نرم ناموفق: %w", err)
	}
	log.Info("سرور متوقف شد")
	return nil
}

func newServer(cfg *config.Config, log *slog.Logger, database *db.DB, r *web.Renderer, m *httpx.Metrics) *http.Server {
	mux := http.NewServeMux()

	// --- دارایی‌های استاتیک با کش طولانی (نام فایل‌ها ثابت است؛ تغییر = تغییر نسخه) ---
	staticHandler := http.StripPrefix("/static/", http.FileServer(http.FS(web.Static())))
	mux.Handle("GET /static/", httpx.NoDirListing(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		staticHandler.ServeHTTP(w, req)
	})))

	// --- سلامت ---
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
		defer cancel()
		if err := database.Ping(ctx); err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("db unavailable"))
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ready"))
	})
	mux.Handle("GET /metrics", m.Handler())

	// --- صفحه اصلی ---
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, req *http.Request) {
		render(w, log, r, "landing", web.Page{
			Title:     "OmegaForm — آزمون آنلاین حرفه‌ای برای موسسات آموزشی",
			Desc:      "سامانه برگزاری آزمون آنلاین: ساخت آزمون، ذخیره خودکار پاسخ‌ها، کارنامه فوری و پایش زنده. آماده برای آزمون‌های چند هزار نفره.",
			Path:      "/",
			Canonical: cfg.BaseURL,
		})
	})

	// --- مسیرهای هنوز ساخته‌نشده: به‌جای 404 خالی، صفحه آبرومند ---
	for _, p := range []string{"GET /login", "GET /signup", "GET /exam", "GET /dashboard", "GET /superadmin"} {
		mux.HandleFunc(p, func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			render(w, log, r, "notfound", web.Page{
				Title: "به‌زودی — OmegaForm",
				Desc:  "این بخش در حال ساخت است.",
				Path:  req.URL.Path,
			})
		})
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		render(w, log, r, "notfound", web.Page{
			Title: "صفحه پیدا نشد — OmegaForm",
			Desc:  "صفحه مورد نظر وجود ندارد.",
			Path:  req.URL.Path,
		})
	})

	// --- زنجیره میان‌افزارها: بیرونی‌ترین اول ---
	var h http.Handler = mux
	h = httpx.BodyLimit(1 << 20)(h) // ۱ مگابایت سقف بدنه
	h = httpx.Security(h)
	h = m.Middleware(h)
	h = httpx.Recover(log)(h)
	h = httpx.Logger(log)(h)
	h = httpx.RequestIDMiddleware(h)

	return &http.Server{
		Addr:              cfg.Addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       cfg.ReadTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		// WriteTimeout عمداً صفر است: هر مقدار غیرصفر اتصال SSE را در نیمه راه می‌کشد.
		// محافظت از کلاینت کند با deadline هر نوشتن (http.ResponseController) انجام می‌شود.
		WriteTimeout: 0,
		ErrorLog:     slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

func render(w http.ResponseWriter, log *slog.Logger, r *web.Renderer, page string, data web.Page) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var buf strings.Builder
	if err := r.Render(&buf, page, data); err != nil {
		log.Error("رندر قالب ناموفق", "page", page, "err", err)
		http.Error(w, "خطای داخلی سرور", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(buf.String()))
}
