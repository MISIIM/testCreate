// OmegaForm — سامانه برگزاری آزمون آنلاین
//
// این فایل نقطه شروع برنامه است: خواندن تنظیمات، اتصال به دیتابیس،
// اجرای مهاجرت‌ها، ساخت روتر و اجرای سرور با خاموشی نرم.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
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
	_ "time/tzdata" // منطقه زمانی تهران بدون وابستگی به tzdata سیستم

	"github.com/misiim/omegaform/internal/admin"
	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/config"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/engine"
	"github.com/misiim/omegaform/internal/httpx"
	"github.com/misiim/omegaform/internal/panel"
	"github.com/misiim/omegaform/web"
)

var (
	version   = "0.1.0-dev"
	commit    = "local"
	buildTime = ""
)

func main() {
	showVersion := flag.Bool("version", false, "Show version and exit")
	migrateOnly := flag.Bool("migrate", false, "Run migrations and exit")
	setPw := flag.String("set-password", "", "Set the password for this phone number and exit")
	hasPw := flag.String("has-password", "", "Check whether this phone number has a password (yes|no) and exit")
	ensureAdm := flag.String("ensure-admin", "", "Confirm super administrator role without changing the password and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("omegaform %s (%s) %s\n", version, commit, buildTime)
		return
	}

	log := newLogger()

	if *setPw != "" {
		if err := setPassword(log, *setPw); err != nil {
			log.Error("Failed to set password", "err", err)
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		return
	}
	// این دو حالت برای نصب‌کننده‌اند: قبل از پرسیدن رمز، ببینیم از قبل دارد یا نه.
	if *hasPw != "" {
		yes, err := hasPassword(log, *hasPw)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(2)
		}
		if yes {
			fmt.Println("yes")
		} else {
			fmt.Println("no")
		}
		return
	}
	if *ensureAdm != "" {
		if err := ensureAdminRole(log, *ensureAdm); err != nil {
			log.Error("Failed to confirm super administrator role", "err", err)
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		return
	}
	// هشدار درباره شماره مدیر کل، پیش از هر کاری: اگر قالب شماره غلط باشد،
	// هیچ کاربری با آن شماره نقش مدیر کل نمی‌گیرد و کاربر فقط «دسترسی ندارید»
	// می‌بیند؛ پس بهتر است همین‌جا و با دستور رفع گفته شود.
	warnSuperPhone(log)

	if err := run(log, *migrateOnly); err != nil {
		log.Error("Startup failed", "err", err)
		os.Exit(1)
	}
}

// warnSuperPhone قالب SUPER_ADMIN_PHONE را بررسی و نتیجه را اعلام می‌کند.
func warnSuperPhone(log *slog.Logger) {
	cfg, err := config.Load()
	if err != nil || cfg.SuperAdminPhone == "" {
		return
	}
	if config.ValidMobile(cfg.SuperAdminPhone) {
		if cfg.SuperAdminPhone != cfg.SuperAdminPhoneRaw {
			log.Info("Super administrator phone normalized", "env", cfg.SuperAdminPhoneRaw, "normalized", cfg.SuperAdminPhone)
		}
		log.Info("Super administrator", "mobile", cfg.SuperAdminPhone)
		return
	}
	log.Warn("SUPER_ADMIN_PHONE is invalid; no user will receive the super administrator role",
		"value", cfg.SuperAdminPhoneRaw,
		"expected_format", "09xxxxxxxxx - 11 digits starting with 09",
		"fix", "sudo sed -i 's|^SUPER_ADMIN_PHONE=.*|SUPER_ADMIN_PHONE=09xxxxxxxxx|' /etc/omegaform/env && sudo systemctl restart omegaform")
}

// adminMobile شماره را یکدست و معتبر می‌کند.
func adminMobile(raw string) (string, error) {
	mobile := auth.NormalizeMobile(raw)
	if !auth.ValidMobile(mobile) {
		return "", fmt.Errorf("Invalid phone number: %q (must be 11 digits starting with 09)", raw)
	}
	return mobile, nil
}

// openAdminDB اتصال دیتابیس را با همان تنظیمات سرویس باز می‌کند.
func openAdminDB() (*db.DB, context.Context, context.CancelFunc, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, err
	}
	database, err := db.Open(cfg.DatabaseURL, cfg.DBMaxOpen, cfg.DBMaxIdle, cfg.DBSetRole)
	if err != nil {
		return nil, nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	return database, ctx, cancel, nil
}

// hasPassword می‌گوید این شماره از قبل رمز دارد یا نه (بدون تغییر چیزی).
// نصب‌کننده با این کار جلوی پرسیدن دوباره رمز در هر به‌روزرسانی را می‌گیرد.
func hasPassword(log *slog.Logger, mobileRaw string) (bool, error) {
	mobile, err := adminMobile(mobileRaw)
	if err != nil {
		return false, err
	}
	database, ctx, cancel, err := openAdminDB()
	if err != nil {
		return false, err
	}
	defer cancel()
	defer database.Close()

	var one int
	err = database.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT 1 FROM users WHERE mobile = $1 AND deleted_at IS NULL
			   AND password_hash IS NOT NULL AND password_hash <> ''`, mobile).Scan(&one)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ensureAdminRole نقش مدیر کل را برای شماره‌ای که از قبل رمز دارد تضمین می‌کند
// و رمز فعلی را دست نمی‌زند؛ برای اجرای دوباره نصب پس از تغییر نسخه.
func ensureAdminRole(log *slog.Logger, mobileRaw string) error {
	mobile, err := adminMobile(mobileRaw)
	if err != nil {
		return err
	}
	database, ctx, cancel, err := openAdminDB()
	if err != nil {
		return err
	}
	defer cancel()
	defer database.Close()

	var uid int64
	var hasPw bool
	err = database.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT id, (password_hash IS NOT NULL AND password_hash <> '')
			   FROM users WHERE mobile = $1 AND deleted_at IS NULL`, mobile).Scan(&uid, &hasPw)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("No account exists for %s; set a password with --set-admin-password --force first", mobile)
	}
	if err != nil {
		return err
	}
	if !hasPw {
		return fmt.Errorf("Account %s has no password; set one with --set-admin-password --force", mobile)
	}
	err = database.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx,
			`UPDATE users SET role = 'super_admin', is_active = true,
			        locked_until = NULL, failed_logins = 0
			  WHERE id = $1`, uid)
		return e
	})
	if err != nil {
		return err
	}
	fmt.Printf("✓ Super administrator role confirmed for %s (existing password preserved)\n", mobile)
	return nil
}

// setPassword رمز عبور یک شماره را تعیین می‌کند. اگر حساب نباشد، به‌عنوان
// مدیر کل ساخته می‌شود. این تنها راه بازیابی رمز مدیر از روی سرور است، چون
// بازیابی از طریق پیامک به سرویس پیامک نیاز دارد.
//
// رمز از متغیر محیطی OMEGAFORM_NEW_PASSWORD یا از stdin خوانده می‌شود تا در
// فهرست پردازه‌ها (ps) و تاریخچه شل دیده نشود.
func setPassword(log *slog.Logger, mobileRaw string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	mobile := auth.NormalizeMobile(mobileRaw)
	if !auth.ValidMobile(mobile) {
		return fmt.Errorf("Invalid phone number: %q", mobileRaw)
	}

	pw := os.Getenv("OMEGAFORM_NEW_PASSWORD")
	if pw == "" {
		fmt.Fprint(os.Stderr, "New password: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("Reading password: %w", err)
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	if msg := auth.ValidatePassword(pw); msg != "" {
		return errors.New("Password must be between 8 and 128 characters")
	}

	database, err := db.Open(cfg.DatabaseURL, cfg.DBMaxOpen, cfg.DBMaxIdle, cfg.DBSetRole)
	if err != nil {
		return err
	}
	defer database.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := database.Migrate(ctx, log); err != nil {
		return err
	}

	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}

	var uid int64
	err = database.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT id FROM users WHERE mobile = $1 AND deleted_at IS NULL`, mobile).Scan(&uid)
	})
	created := false
	if errors.Is(err, sql.ErrNoRows) {
		err = database.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `
				INSERT INTO users (full_name, mobile, mobile_verified_at, role, password_hash)
				VALUES ('مدیر کل', $1, now(), 'super_admin', $2)
				RETURNING id`, mobile, hash).Scan(&uid)
		})
		if err != nil {
			return fmt.Errorf("Creating administrator account: %w", err)
		}
		created = true
	} else if err != nil {
		return err
	}

	if !created {
		err = database.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, e := tx.ExecContext(ctx, `
				UPDATE users SET password_hash = $2, role = 'super_admin',
				       mobile_verified_at = COALESCE(mobile_verified_at, now()),
				       is_active = true, locked_until = NULL, failed_logins = 0
				 WHERE id = $1`, uid, hash)
			return e
		})
		if err != nil {
			return err
		}
	}

	fmt.Printf("✓ Password set for %s (user_id=%d, role: super administrator)\n", mobile, uid)
	if cfg.SuperAdminPhone != "" && cfg.SuperAdminPhone != mobile {
		fmt.Printf("  Note: the configured super administrator phone is %s. To access /admin, log in with that number\n"+
			"        or update SUPER_ADMIN_PHONE in /etc/omegaform/env.\n", cfg.SuperAdminPhone)
	}
	fmt.Println("  Login: /login using the phone and password you set")
	return nil
}

// waitForDB تا رسیدن دیتابیس صبر می‌کند (حداکثر deadline).
func waitForDB(ctx context.Context, log *slog.Logger, database *db.DB, deadline time.Duration) error {
	start := time.Now()
	var lastErr error
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		lastErr = database.Ping(pingCtx)
		cancel()
		if lastErr == nil {
			return nil
		}
		if time.Since(start) >= deadline {
			return fmt.Errorf("Could not connect to the database after %s: %w", deadline, lastErr)
		}
		log.Warn("Database unavailable; retrying", "err", lastErr,
			"elapsed", time.Since(start).Round(time.Second).String())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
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
	database.SetAdminRole(cfg.DBAdminRole)

	// اگر PostgreSQL در حال ری‌استارت باشد، بلافاصله خارج نمی‌شویم؛
	// چند ده ثانیه صبر می‌کنیم تا سرویس در حلقه شکست نیفتد.
	if err := waitForDB(ctx, log, database, 60*time.Second); err != nil {
		return err
	}
	log.Info("Database connected")

	migCtx, migCancel := context.WithTimeout(ctx, 5*time.Minute)
	if err := database.Migrate(migCtx, log); err != nil {
		migCancel()
		return err
	}
	if cfg.AutoRoles {
		// فقط در توسعه. در production نصب‌کننده نقش‌ها را با کاربر postgres می‌سازد،
		// چون کاربر اپ عمداً مجوز CREATE ROLE ندارد.
		if err := database.EnsureRoles(migCtx); err != nil {
			log.Warn("Failed to configure database roles", "err", err,
				"hint", "Create the roles once as postgres or set AUTO_ROLES=false")
		}
	}
	// Import legacy lists automatically after the schema is ready. Per-tenant
	// transactions are retryable from the groups page if startup hits an error.
	if err := panel.InitializeLegacyGroups(migCtx, database); err != nil {
		log.Error("Participant group migration incomplete; it will be retried", "err", err)
	}
	migCancel()
	log.Info("Database schema is up to date")

	if migrateOnly {
		return nil
	}

	m := httpx.NewMetrics()
	m.Pool = func() (int, int, int, int, int64) {
		s := database.Stats()
		return s.Open, s.InUse, s.Idle, s.MaxOpen, s.WaitN
	}

	web.SetVersion(version)
	web.SetBuildInfo(version, commit, buildTime)
	renderer := web.NewRenderer()
	srv := newServer(cfg, log, database, renderer, m)
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		(&engine.App{DB: database, Log: log}).RunExpiryWorker(workerCtx)
	}()
	defer func() { stopWorker(); <-workerDone }()

	errCh := make(chan error, 1)
	go func() {
		log.Info("Server started", "addr", cfg.Addr, "env", cfg.Env, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("Shutdown signal received")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("Graceful shutdown failed: %w", err)
	}
	log.Info("Server stopped")
	return nil
}

// Rate-limit authenticated exam traffic per attempt, while a separate IP
// ceiling still bounds arbitrary or forged cookies. This avoids treating an
// entire classroom behind a shared NAT as one participant.
func examRequestRateKey(r *http.Request, clientIP func(*http.Request) string) string {
	code := r.PathValue("code")
	if len(code) > 0 && len(code) <= 64 {
		if c, err := r.Cookie("of_att_" + strings.ToLower(code)); err == nil && len(c.Value) > 0 && len(c.Value) <= 128 {
			hash := sha256.Sum256([]byte(c.Value))
			return fmt.Sprintf("attempt:%x", hash)
		}
	}
	return "ip:" + clientIP(r)
}

func allowLargeRequestBody(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	if r.URL.Path == "/admin/settings/branding" || r.URL.Path == "/admin/system/branding" || r.URL.Path == "/admin/media/upload" || r.URL.Path == "/app/participants/groups/import" || isGroupPreviewForm(r) {
		return true
	}
	return strings.HasPrefix(r.URL.Path, "/app/exams/") && strings.HasSuffix(r.URL.Path, "/questions")
}

// Editing up to 500 Unicode rows can exceed the standard 1 MiB form limit.
// Cap these two forms separately before CSRF parses them, not at 42 MiB.
func isGroupPreviewForm(r *http.Request) bool {
	return r.Method == http.MethodPost && (r.URL.Path == "/app/participants/groups/import/review" || r.URL.Path == "/app/participants/groups/import/commit")
}
func limitGroupPreviewForm(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isGroupPreviewForm(r) {
			r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
		}
		next.ServeHTTP(w, r)
	})
}

// configureOTP keeps development codes out of deployed environments and fails
// closed when the configured SMS service has no actual sender.
func configureOTP(s *auth.Service, cfg *config.Config, log *slog.Logger) {
	s.ExposeOTP = cfg.Env == "development"
	if cfg.ExposeOTP && cfg.Env != "development" {
		log.Error("EXPOSE_OTP ignored outside development")
	}
	// Enabling SMS must never silently fall back to exposed development codes.
	if cfg.SMSEnabled {
		s.ExposeOTP = false
		if cfg.SMSIRConfigured() && s.Sender == nil {
			sender, err := auth.NewSMSIRSender(auth.SMSIRConfig{
				APIKey: cfg.SMSIRAPIKey, TemplateID: cfg.SMSIRTemplateID,
				ParamName: cfg.SMSIRParamName, BaseURL: cfg.SMSIRBaseURL,
			})
			if err != nil {
				log.Error("sms.ir sender configuration failed")
			} else {
				s.Sender = sender
			}
		}
	}
	s.SuperPhone = cfg.SuperAdminPhone
	s.OTPEnabled = cfg.SMSEnabled
	if cfg.SMSEnabled && !s.OTPAvailable() {
		log.Error("SMS login disabled: no SMS provider is configured")
	}
}

func newServer(cfg *config.Config, log *slog.Logger, database *db.DB, r *web.Renderer, m *httpx.Metrics) *http.Server {
	brandName, _ := database.Setting(context.Background(), "site_name")
	brandDesc, _ := database.Setting(context.Background(), "site_description")
	brandColor, _ := database.Setting(context.Background(), "site_color")
	web.SetSiteBranding(brandName, brandDesc, brandColor)
	mux := http.NewServeMux()
	secureCookies := strings.HasPrefix(cfg.BaseURL, "https://")

	// --- باندل مشترک CSS/JS: یک درخواست به‌جای هفت درخواست ---
	serveBundle := func(kind, ctype string, body func() []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			b := body()
			w.Header().Set("Content-Type", ctype)
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			_, _ = w.Write(b)
		}
	}
	mux.HandleFunc("GET /static/b/site.css", serveBundle("css", "text/css; charset=utf-8", web.CSSBundle))
	mux.HandleFunc("GET /static/b/site.js", serveBundle("js", "text/javascript; charset=utf-8", web.JSBundle))

	// --- دارایی‌های استاتیک با کش طولانی ---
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
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := database.Ping(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("db unavailable"))
			return
		}
		_, _ = w.Write([]byte("ready"))
	})
	// --- احراز هویت ---
	authSvc := auth.New(database, log, cfg.Secret, secureCookies)
	authSvc.RequireAuthForMultipart = allowLargeRequestBody
	configureOTP(authSvc, cfg, log)
	if cfg.SMTPHost != "" || cfg.SMTPFrom != "" {
		mailer, err := auth.NewSMTPSender(auth.SMTPConfig{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.SMTPFrom, Mode: cfg.SMTPMode})
		if err != nil {
			log.Error("SMTP configuration invalid; email verification disabled")
		} else {
			authSvc.Mailer = mailer
		}
	}
	mux.Handle("GET /metrics", authSvc.RequireSuper(m.Handler()))
	if cfg.TrustedProxies {
		if err := authSvc.SetTrustedProxyCIDRs(cfg.TrustedProxyCIDRs); err != nil {
			log.Error("Invalid authentication proxy configuration; forwarded headers ignored", "err", err)
		}
	}

	// راه تماس پشتیبانی: مقدار ذخیره‌شده در پنل مدیر اولویت دارد؛ وگرنه متغیر محیطی.
	// اگر هیچ‌کدام نبود، صفحه ورود به‌جای «با پشتیبانی تماس بگیر» یک راه تماس واقعی ندارد.
	authSvc.SetSupportContact(cfg.SupportContact, cfg.SupportURL)
	if v, err := database.Setting(context.Background(), "support_contact"); err == nil && v != "" {
		// مقدار ذخیره‌شده در پنل، همیشه بر متغیر محیطی مقدم است.
		authSvc.SetSupportContact(v, "")
	}
	authSvc.LoadSiteFlags(context.Background())

	renderAuth := func(w http.ResponseWriter, req *http.Request, layout, page string, data any, title string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		var b strings.Builder
		if err := r.RenderLayout(&b, layout, page, web.Page{
			Theme: web.ThemeFor(req),
			Title: title, Path: req.URL.Path,
			User: auth.From(req.Context()), CSRF: auth.CSRFFor(req), Data: data,
		}); err != nil {
			log.Error("Failed to render login page", "err", err)
			http.Error(w, "خطای داخلی سرور", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(b.String()))
	}

	mux.HandleFunc("POST /login/email", authSvc.EmailLogin(renderAuth))
	mux.HandleFunc("POST /login/email/signup", authSvc.EmailSignup(renderAuth))
	mux.HandleFunc("POST /login/email/verify", authSvc.EmailSignupVerify(renderAuth))
	mux.HandleFunc("GET /login", authSvc.LoginGet(renderAuth))
	mux.HandleFunc("POST /login", authSvc.PasswordLogin(renderAuth))
	// Phone signup must use SMS verification, not the legacy unverified form.
	mux.HandleFunc("POST /login/code", authSvc.LoginSend(renderAuth))
	mux.HandleFunc("POST /login/verify", authSvc.LoginVerify(renderAuth))
	mux.HandleFunc("POST /logout", authSvc.LogoutHandler)
	securityRender := func(w http.ResponseWriter, req *http.Request, d auth.RecoveryData) {
		if user := auth.From(req.Context()); user != nil {
			_ = database.InPlainTx(req.Context(), func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `SELECT COALESCE(email,'') FROM users WHERE id=$1 AND email_verified_at IS NOT NULL`, user.ID).Scan(&d.CurrentEmail)
			})
		}
		d.EmailAvailable = authSvc.Mailer != nil
		p := &panel.App{DB: database, Log: log, R: r, Auth: authSvc}
		p.Render(w, req, "panel", "account_security", "امنیت حساب", "کدهای بازیابی حساب", d)
	}
	recoveryRender := func(w http.ResponseWriter, req *http.Request, d auth.RecoveryData) {
		d.SMSAvailable = authSvc.SMSRecoveryAvailable(req.Context())
		renderAuth(w, req, "layout", "account_recovery", d, "بازیابی رمز عبور")
	}
	mux.HandleFunc("GET /recovery", authSvc.RecoveryForm(recoveryRender))
	mux.HandleFunc("POST /recovery", authSvc.RecoveryReset(recoveryRender))
	mux.HandleFunc("GET /recovery/sms", authSvc.SMSRecoveryForm(recoveryRender))
	mux.HandleFunc("POST /recovery/sms/send", authSvc.SMSRecoverySend(recoveryRender))
	mux.HandleFunc("POST /recovery/sms/reset", authSvc.SMSRecoveryReset(recoveryRender))
	mux.Handle("POST /app/security/email", authSvc.RequireUser(authSvc.EmailLinkSend(securityRender)))
	mux.Handle("POST /app/security/email/verify", authSvc.RequireUser(authSvc.EmailLinkVerify(securityRender)))
	mux.Handle("GET /app/security", authSvc.RequireUser(authSvc.RecoverySettings(securityRender)))
	mux.Handle("POST /app/security/generate", authSvc.RequireUser(authSvc.RecoveryGenerate(securityRender)))
	mux.Handle("POST /app/security/confirm", authSvc.RequireUser(authSvc.RecoveryConfirm(securityRender)))

	// --- پنل مشتری ---
	pnl := &panel.App{DB: database, Log: log, R: r, Auth: authSvc, BaseURL: cfg.BaseURL, Secret: cfg.Secret, MediaDir: cfg.MediaDir}
	mux.HandleFunc("GET /media/{id}", pnl.ServeQuestionImage)
	user := authSvc.RequireUser
	mux.Handle("GET /app", user(http.HandlerFunc(pnl.Dashboard)))
	mux.Handle("GET /app/participants", user(http.HandlerFunc(pnl.Groups)))
	mux.Handle("GET /app/participants/exams", user(http.HandlerFunc(pnl.Participants)))
	mux.Handle("GET /app/participants/template.xlsx", user(http.HandlerFunc(pnl.ParticipantTemplate)))
	mux.Handle("POST /app/participants/groups", user(http.HandlerFunc(pnl.CreateGroup)))
	mux.Handle("POST /app/participants/groups/rename", user(http.HandlerFunc(pnl.RenameGroup)))
	mux.Handle("POST /app/participants/groups/delete", user(http.HandlerFunc(pnl.DeleteGroup)))
	mux.Handle("POST /app/participants/groups/people/bulk", user(http.HandlerFunc(pnl.BulkGroupPeople)))
	mux.Handle("POST /app/participants/groups/person/edit", user(http.HandlerFunc(pnl.EditGroupPerson)))
	mux.Handle("POST /app/participants/groups/person", user(http.HandlerFunc(pnl.AddGroupPerson)))
	mux.Handle("POST /app/participants/groups/person/remove", user(http.HandlerFunc(pnl.RemoveGroupPerson)))
	mux.Handle("POST /app/participants/groups/person/credentials", user(http.HandlerFunc(pnl.ResolveGroupPerson)))
	mux.Handle("POST /app/participants/groups/exam", user(http.HandlerFunc(pnl.GroupExam)))
	mux.Handle("POST /app/participants/groups/import", user(http.HandlerFunc(pnl.PreviewGroupImport)))
	mux.Handle("POST /app/participants/groups/import/review", user(http.HandlerFunc(pnl.ReviewGroupImport)))
	mux.Handle("POST /app/participants/groups/import/commit", user(http.HandlerFunc(pnl.CommitGroupImport)))
	legacyRoster := user(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "فهرست را از بخش گروه‌های شرکت‌کنندگان مدیریت کنید.", http.StatusConflict)
	}))
	mux.Handle("POST /app/participants/upload", legacyRoster)
	mux.Handle("POST /app/participants/manual", legacyRoster)
	mux.Handle("GET /app/surveys", user(http.HandlerFunc(pnl.Surveys)))
	mux.Handle("GET /app/surveys/new", user(http.HandlerFunc(pnl.NewSurvey)))
	mux.Handle("POST /app/surveys", user(http.HandlerFunc(pnl.CreateSurvey)))
	mux.Handle("GET /app/surveys/{id}", user(http.HandlerFunc(pnl.SurveyDetail)))
	mux.Handle("GET /app/surveys/{id}/configure", user(http.HandlerFunc(pnl.SurveyConfigure)))
	mux.Handle("POST /app/surveys/{id}/configure", user(http.HandlerFunc(pnl.SaveSurveyConfiguration)))
	mux.Handle("POST /app/surveys/{id}/copy", user(http.HandlerFunc(pnl.CopySurvey)))
	mux.Handle("GET /app/surveys/{id}/questions/new", user(http.HandlerFunc(pnl.SurveyQuestionForm)))
	mux.Handle("POST /app/surveys/{id}/questions", user(http.HandlerFunc(pnl.CreateSurveyQuestion)))
	mux.Handle("POST /app/surveys/{id}/questions/{question}/delete", user(http.HandlerFunc(pnl.DeleteSurveyQuestion)))
	mux.Handle("POST /app/surveys/{id}/status", user(http.HandlerFunc(pnl.SurveyStatus)))
	mux.Handle("GET /app/surveys/{id}/delete", user(http.HandlerFunc(pnl.DeleteSurveyForm)))
	mux.Handle("POST /app/surveys/{id}/delete", user(http.HandlerFunc(pnl.DeleteSurvey)))
	mux.Handle("GET /app/surveys/{id}/preview", user(http.HandlerFunc(pnl.SurveyPreview)))
	mux.Handle("GET /app/surveys/{id}/results", user(http.HandlerFunc(pnl.SurveyResults)))
	mux.Handle("GET /app/surveys/{id}/results.csv", user(http.HandlerFunc(pnl.ExportSurveyResults)))
	// Lightweight per-instance throttling; never treat this as identity verification.
	surveyRate := httpx.NewRateLimiter(30, 20).Middleware(authSvc.ClientIP)
	mux.Handle("GET /s/{code}", surveyRate(http.HandlerFunc(pnl.SurveyPublic)))
	mux.Handle("POST /s/{code}", surveyRate(http.HandlerFunc(pnl.SubmitSurvey)))
	mux.Handle("GET /app/exams", user(http.HandlerFunc(pnl.Exams)))
	mux.Handle("GET /app/exams/new", user(http.HandlerFunc(pnl.NewExamForm)))
	mux.Handle("POST /app/exams", user(http.HandlerFunc(pnl.CreateExam)))
	mux.Handle("POST /app/exams/{id}/roster/preview", legacyRoster)
	mux.Handle("POST /app/exams/{id}/roster/review", legacyRoster)
	mux.Handle("POST /app/exams/{id}/roster/commit", legacyRoster)
	mux.Handle("GET /app/exams/{id}", user(http.HandlerFunc(pnl.ExamDetail)))
	mux.Handle("POST /app/exams/{id}/schedule", user(http.HandlerFunc(pnl.UpdateSchedule)))
	mux.Handle("POST /app/exams/{id}/navigation", user(http.HandlerFunc(pnl.UpdateExamNavigation)))
	mux.Handle("POST /app/exams/{id}/monitoring", user(http.HandlerFunc(pnl.UpdateExamMonitoring)))
	mux.Handle("POST /app/exams/{id}/publish", user(http.HandlerFunc(pnl.Publish)))
	mux.Handle("POST /app/exams/{id}/close", user(http.HandlerFunc(pnl.Close)))
	mux.Handle("POST /app/exams/{id}/reopen", user(http.HandlerFunc(pnl.Reopen)))
	mux.Handle("POST /app/exams/{id}/delete", user(http.HandlerFunc(pnl.DeleteExam)))
	mux.Handle("GET /app/exams/{id}/questions/new", user(http.HandlerFunc(pnl.NewQuestionForm)))
	mux.Handle("POST /app/exams/{id}/questions", user(http.HandlerFunc(pnl.CreateQuestion)))
	mux.Handle("GET /app/exams/{id}/questions/{question}/edit", user(http.HandlerFunc(pnl.EditQuestionForm)))
	mux.Handle("POST /app/exams/{id}/questions/{question}/edit", user(http.HandlerFunc(pnl.UpdateQuestion)))
	mux.Handle("GET /app/exams/{id}/questions/{question}/image-description", user(http.HandlerFunc(pnl.QuestionImageDescriptionForm)))
	mux.Handle("POST /app/exams/{id}/questions/{question}/image-description", user(http.HandlerFunc(pnl.UpdateQuestionImageDescription)))
	mux.Handle("GET /app/exams/{id}/results", user(http.HandlerFunc(pnl.Results)))
	mux.Handle("GET /app/exams/{id}/attempts/{attempt}/grade", user(http.HandlerFunc(pnl.AttemptGradeForm)))
	mux.Handle("POST /app/exams/{id}/attempts/{attempt}/grade", user(http.HandlerFunc(pnl.GradeAttempt)))
	mux.Handle("GET /app/exams/{id}/results.csv", user(http.HandlerFunc(pnl.ExportResults)))
	mux.Handle("GET /app/billing", user(http.HandlerFunc(pnl.Billing)))
	mux.Handle("POST /app/billing/request", user(http.HandlerFunc(pnl.RequestUpgrade)))

	// --- دسترسی: اعضا، دعوت، سوییچ فضای کاری ---
	mux.Handle("GET /app/members", user(http.HandlerFunc(pnl.Members)))
	mux.Handle("POST /app/members/invite", user(http.HandlerFunc(pnl.InviteMember)))
	mux.Handle("POST /app/members/add", user(http.HandlerFunc(pnl.AddMember)))
	mux.Handle("POST /app/members/{id}/role", user(http.HandlerFunc(pnl.SetMemberRole)))
	mux.Handle("POST /app/members/{id}/remove", user(http.HandlerFunc(pnl.RemoveMember)))
	mux.Handle("POST /app/members/invites/{id}/revoke", user(http.HandlerFunc(pnl.RevokeInvite)))
	mux.Handle("POST /app/workspace", user(http.HandlerFunc(pnl.SwitchWorkspace)))
	mux.Handle("GET /join/{token}", http.HandlerFunc(pnl.Join))

	// --- پنل مدیر ---
	adm := &admin.App{DB: database, Log: log, R: r, Env: cfg.Env, Addr: cfg.Addr, UploadDir: cfg.MediaDir,
		EnvSupportFn:                 func() string { return cfg.SupportContact },
		SMSRecoveryProviderAvailable: authSvc.OTPEnabled && !authSvc.ExposeOTP && authSvc.Sender != nil,
		EmailProviderAvailable:       authSvc.Mailer != nil,
		SaveSetting: func(ctx context.Context, key, value string) error {
			var uid int64
			if u := auth.From(ctx); u != nil {
				uid = u.ID
			}
			if err := database.SaveSetting(ctx, key, value, uid); err != nil {
				return err
			}
			// صفحه ورود بدون ری‌استارت همان مقدار را ببیند. اگر مقدار خالی
			// شد (یعنی حذف تنظیم) به متغیر محیطی برمی‌گردیم تا رفتار همان
			// چیزی باشد که پس از ری‌استارت اتفاق می‌افتد.
			if key == "support_contact" {
				if strings.TrimSpace(value) == "" {
					authSvc.SetSupportContact(cfg.SupportContact, cfg.SupportURL)
				} else {
					authSvc.SetSupportContact(value, "")
				}
			}
			authSvc.ApplySiteSetting(key, value)
			if key == "site_name" || key == "site_description" || key == "site_color" {
				name, _ := database.Setting(ctx, "site_name")
				desc, _ := database.Setting(ctx, "site_description")
				color, _ := database.Setting(ctx, "site_color")
				web.SetSiteBranding(name, desc, color)
			}
			return nil
		}}
	super := authSvc.RequireSuper
	mux.Handle("GET /admin", super(http.HandlerFunc(adm.Home)))
	mux.Handle("GET /admin/requests", super(http.HandlerFunc(adm.Requests)))
	mux.Handle("POST /admin/requests/{id}", super(http.HandlerFunc(adm.ResolveRequest)))
	mux.Handle("GET /admin/system", super(http.HandlerFunc(adm.System)))
	mux.Handle("GET /admin/settings", super(http.HandlerFunc(adm.Settings)))
	mux.Handle("POST /admin/settings/support", super(http.HandlerFunc(adm.SaveSupport)))
	mux.Handle("POST /admin/settings/sms-recovery", super(http.HandlerFunc(adm.SaveSMSRecovery)))
	mux.Handle("POST /admin/settings/branding", super(http.HandlerFunc(adm.SaveBranding)))
	mux.Handle("POST /admin/settings/access", super(http.HandlerFunc(adm.SaveAccess)))
	mux.Handle("POST /admin/settings/plans", super(http.HandlerFunc(adm.SavePlans)))
	mux.Handle("POST /admin/system/support", super(http.HandlerFunc(adm.SaveSupport)))
	mux.Handle("POST /admin/system/sms-recovery", super(http.HandlerFunc(adm.SaveSMSRecovery)))
	mux.Handle("POST /admin/system/branding", super(http.HandlerFunc(adm.SaveBranding)))
	mux.Handle("GET /admin/media", super(http.HandlerFunc(adm.Media)))
	mux.Handle("POST /admin/media/upload", super(http.HandlerFunc(adm.UploadMedia)))
	mux.Handle("GET /admin/media/{id}/file", super(http.HandlerFunc(adm.MediaFile)))
	mux.Handle("POST /admin/media/{id}/{target}", super(http.HandlerFunc(adm.UseMediaAsBrand)))
	mux.Handle("POST /admin/media/{id}/delete", super(http.HandlerFunc(adm.DeleteMedia)))
	mux.HandleFunc("GET /site-assets/{asset}", adm.BrandAsset)
	mux.Handle("GET /admin/tenants", super(http.HandlerFunc(adm.Tenants)))
	mux.Handle("POST /admin/tenants/{id}/plan", super(http.HandlerFunc(adm.SetPlan)))
	mux.Handle("POST /admin/tenants/{id}/status", super(http.HandlerFunc(adm.SetStatus)))
	mux.Handle("POST /admin/tenants/{id}/seats", super(http.HandlerFunc(adm.SetSeats)))

	// --- موتور آزمون (شرکت‌کننده، بدون ورود) ---
	eng := &engine.App{DB: database, Log: log, R: r, Secret: cfg.Secret, BaseURL: cfg.BaseURL, ClientIP: authSvc.ClientIP}
	examIPRate := httpx.NewRateLimiter(6000, 1000).Middleware(authSvc.ClientIP)
	examRate := httpx.NewRateLimiter(120, 40).Middleware(func(req *http.Request) string {
		return examRequestRateKey(req, authSvc.ClientIP)
	})
	examStartRate := httpx.NewRateLimiter(600, 200).Middleware(authSvc.ClientIP)
	mux.Handle("GET /e/{code}", examIPRate(http.HandlerFunc(eng.Join)))
	mux.Handle("POST /e/{code}/start", examIPRate(examStartRate(http.HandlerFunc(eng.Start))))
	mux.Handle("GET /e/{code}/take", examIPRate(examRate(http.HandlerFunc(eng.Take))))
	mux.Handle("GET /e/{code}/state", examIPRate(examRate(http.HandlerFunc(eng.State))))
	mux.Handle("GET /e/{code}/clock", examIPRate(examRate(http.HandlerFunc(eng.Clock))))
	mux.Handle("POST /e/{code}/answer", examIPRate(examRate(http.HandlerFunc(eng.Answer))))
	mux.Handle("POST /e/{code}/advance", examIPRate(examRate(http.HandlerFunc(eng.Advance))))
	mux.Handle("POST /e/{code}/submit", examIPRate(examRate(http.HandlerFunc(eng.Submit))))
	mux.Handle("POST /e/{code}/event", examIPRate(examRate(http.HandlerFunc(eng.Event))))
	mux.Handle("GET /e/{code}/done", examIPRate(examRate(http.HandlerFunc(eng.Done))))

	// --- صفحه اصلی ---
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, req *http.Request) {
		render(w, log, r, "landing", web.Page{
			Title:     "OmegaForm — آزمون آنلاین حرفه‌ای برای موسسات آموزشی",
			Desc:      "سامانه برگزاری آزمون آنلاین: ساخت آزمون، ذخیره خودکار پاسخ‌ها، کارنامه فوری و خروجی CSV نتایج. آماده برای آزمون‌های چند هزار نفره.",
			Path:      "/",
			Canonical: cfg.BaseURL,
			User:      auth.From(req.Context()),
			CSRF:      auth.CSRFFor(req),
			Theme:     web.ThemeFor(req),
		})
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		// صفحهٔ ۴۰۴ نباید کش شود: نشانی ممکن است بعداً واقعی شود.
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNotFound)
		render(w, log, r, "notfound", web.Page{
			Title: "صفحه پیدا نشد — OmegaForm",
			Desc:  "صفحه مورد نظر وجود ندارد.",
			Path:  req.URL.Path,
			Theme: web.ThemeFor(req),
			User:  auth.From(req.Context()),
		})
	})

	// --- زنجیره میان‌افزارها: بیرونی‌ترین اول ---
	var h http.Handler = mux
	h = httpx.Gzip(h) // فشرده‌سازی متن‌ها (~۸۵٪ کوچک‌تر)
	h = httpx.Security(h)
	h = m.Middleware(h)
	h = authSvc.CSRF(h)
	h = authSvc.MaintenanceGate(h)
	h = authSvc.Middleware(h)
	h = limitGroupPreviewForm(h)
	// سقف بدنه باید بیرون CSRF باشد تا حتی خواندن فیلد توکن، بدنه نامحدود نخواند.
	h = httpx.BodyLimitWhen(1<<20, allowLargeRequestBody, 42<<20)(h)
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
		WriteTimeout: 0,
		ErrorLog:     slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}

func render(w http.ResponseWriter, log *slog.Logger, r *web.Renderer, page string, data web.Page) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var buf strings.Builder
	if err := r.Render(&buf, page, data); err != nil {
		log.Error("Failed to render template", "page", page, "err", err)
		http.Error(w, "خطای داخلی سرور", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(buf.String()))
}
