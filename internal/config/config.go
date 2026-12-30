// Package config تمام تنظیمات برنامه را از متغیرهای محیطی می‌خواند و
// در زمان راه‌اندازی اعتبارسنجی می‌کند (fail fast — نه خطای نیمه‌راه).
package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	MediaDir           string // مسیر فایل‌های بارگذاری‌شده
	Env                string // production | development
	Addr               string // آدرس شنود، مثلاً 127.0.0.1:8080
	DatabaseURL        string // postgres://...
	DBSetRole          string // فقط برای توسعه: نقشی که هر تراکنش به آن سوییچ می‌کند
	DBMaxOpen          int    // سقف اتصال pool
	DBMaxIdle          int
	Secret             []byte // کلید امضای کوکی‌ها و توکن شرکت‌کننده
	BaseURL            string // برای لینک‌های مطلق (بازگشت از درگاه، ایمیل)
	ReadTimeout        time.Duration
	WriteTimeout       time.Duration
	IdleTimeout        time.Duration
	ShutdownGrace      time.Duration
	TrustedProxies     bool   // enable explicitly trusted proxy CIDRs
	TrustedProxyCIDRs  string // comma-separated proxy network ranges
	AutoRoles          bool   // ساخت خودکار نقش‌های دیتابیس هنگام شروع (فقط توسعه)
	DBAdminRole        string // نقش BYPASSRLS برای پنل مدیر
	SuperAdminPhone    string // شماره‌ای که با ورودش نقش مدیر کل می‌گیرد (یکدست‌شده)
	SuperAdminPhoneRaw string // همان مقدار، پیش از یکدست‌سازی (برای پیام خطا)
	ExposeOTP          bool   // نمایش کد ورود در صفحه (فقط توسعه/بدون پیامک)
	SMSEnabled         bool   // سرویس پیامک وصل است → ورود با کد فعال می‌شود
	SMSIRAPIKey        string // کلید خصوصی API، هرگز نباید ثبت شود
	SMSIRTemplateID    int
	SMSIRParamName     string
	SMSIRBaseURL       string
	SMTPHost           string
	SMTPPort           string
	SMTPUsername       string
	SMTPPassword       string
	SMTPFrom           string
	SMTPMode           string
	SupportContact     string // راه تماس پشتیبانی برای «رمز را فراموش کردم» (ایمیل/تلفن/آیدی)
	SupportURL         string // لینک تماس پشتیبانی (اختیاری)؛ پیش‌فرض پیوند wa.me اگر تلفن باشد
}

// Load تنظیمات را می‌سازد. اگر متغیر حیاتی نبود، خطای صریح می‌دهد.
func Load() (*Config, error) {
	c := &Config{
		MediaDir:    env("MEDIA_DIR", "/var/lib/omegaform/media"),
		Env:         env("APP_ENV", "production"),
		Addr:        env("APP_ADDR", "127.0.0.1:8080"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		DBSetRole:   os.Getenv("DB_SET_ROLE"),
		DBMaxOpen:   envInt("DB_MAX_OPEN", 12),
		DBMaxIdle:   envInt("DB_MAX_IDLE", 4),
		BaseURL:     env("APP_BASE_URL", "http://localhost:8080"),
		// زمان کامل خواندن درخواست باید برای آپلودهای کند کافی باشد؛ سقف بدنه
		// با MaxBytesReader محدود است و ReadHeaderTimeout جداگانه جلوی هدرهای کند را می‌گیرد.
		ReadTimeout:        5 * time.Minute,
		WriteTimeout:       0, // صفر لازم است تا SSE کشته نشود؛ محافظتش با deadline هر نوشتن است
		IdleTimeout:        120 * time.Second,
		ShutdownGrace:      20 * time.Second,
		TrustedProxies:     envBool("TRUST_PROXY", true),
		TrustedProxyCIDRs:  env("TRUSTED_PROXY_CIDRS", "127.0.0.1/32,::1/128"),
		AutoRoles:          envBool("AUTO_ROLES", true),
		DBAdminRole:        env("DB_ADMIN_ROLE", "exam_admin"),
		SuperAdminPhoneRaw: strings.TrimSpace(os.Getenv("SUPER_ADMIN_PHONE")),
		ExposeOTP:          envBool("EXPOSE_OTP", false),
		SMSEnabled:         envBool("SMS_ENABLED", false),
		SMSIRAPIKey:        strings.TrimSpace(os.Getenv("SMSIR_API_KEY")),
		SMSIRTemplateID:    envInt("SMSIR_TEMPLATE_ID", 0),
		SMSIRParamName:     env("SMSIR_PARAM_NAME", "CODE"),
		SMSIRBaseURL:       env("SMSIR_BASE_URL", "https://api.sms.ir"),
		SMTPHost:           strings.TrimSpace(os.Getenv("SMTP_HOST")),
		SMTPPort:           env("SMTP_PORT", "587"),
		SMTPUsername:       os.Getenv("SMTP_USERNAME"),
		SMTPPassword:       os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:           strings.TrimSpace(os.Getenv("SMTP_FROM")),
		SMTPMode:           env("SMTP_MODE", "starttls"),
		SupportContact:     strings.TrimSpace(os.Getenv("SUPPORT_CONTACT")),
		SupportURL:         strings.TrimSpace(os.Getenv("SUPPORT_URL")),
	}

	// شماره مدیر کل با همان قاعده‌ای یکدست می‌شود که ورودی فرم ورود؛ وگرنه
	// «+98912…» یا «0912… » در فایل env هرگز با شماره کاربر برابر نمی‌شود.
	c.SuperAdminPhone = normalizeMobile(c.SuperAdminPhoneRaw)

	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("config: DATABASE_URL is required")
	}

	if s := os.Getenv("APP_SECRET"); s != "" {
		if len(s) < 32 {
			return nil, fmt.Errorf("config: APP_SECRET must be at least 32 characters")
		}
		c.Secret = []byte(s)
	} else {
		if c.Env == "production" {
			return nil, fmt.Errorf("config: APP_SECRET is required in production")
		}
		// در توسعه یک کلید موقت می‌سازیم تا نیازی به تنظیم دستی نباشد.
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		c.Secret = []byte(hex.EncodeToString(b))
	}

	if c.DBMaxOpen < 2 {
		return nil, fmt.Errorf("config: DB_MAX_OPEN must be at least 2")
	}
	return c, nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envBool(k string, def bool) bool {
	if v := os.Getenv(k); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

var (
	nonDigits = regexp.MustCompile(`[^0-9]`)
	mobileRe  = regexp.MustCompile(`^09[0-9]{9}$`)
)

// normalizeMobile ارقام فارسی را به لاتین برمی‌گرداند و پیش‌شماره‌های
// 0098/98/+98 و قالب ۹ رقمی بدون صفر را به شکل استاندارد 09xxxxxxxxx درمی‌آورد.
func normalizeMobile(in string) string {
	in = strings.NewReplacer(
		"۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4",
		"۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9",
	).Replace(in)
	in = nonDigits.ReplaceAllString(in, "")
	switch {
	case strings.HasPrefix(in, "0098"):
		in = "0" + in[4:]
	case strings.HasPrefix(in, "98") && len(in) == 12:
		in = "0" + in[2:]
	case strings.HasPrefix(in, "9") && len(in) == 10:
		in = "0" + in
	}
	return in
}

// ValidMobile شماره موبایل ایران را می‌سنجد: ۱۱ رقم و با 09 شروع شود.
func ValidMobile(m string) bool { return mobileRe.MatchString(m) }

// SMSIRConfigured reports whether a provider can be initialized.
func (c *Config) SMSIRConfigured() bool {
	return c != nil && c.SMSEnabled && c.SMSIRAPIKey != "" && c.SMSIRTemplateID > 0
}
