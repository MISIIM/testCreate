package web

import (
	"runtime"
	"time"
)

// اطلاعات بیلد از ldflags پر می‌شود (install.sh):
//
//	-X main.version=... -X main.commit=... -X main.buildTime=...
var (
	appVersion = "0.1.0-dev"
	appCommit  = "local"
	appBuilt   = ""
	appStarted = time.Now()
)

// SetBuildInfo نسخه، کامیت و زمان ساخت را ثبت می‌کند.
func SetBuildInfo(version, commit, built string) {
	if version != "" {
		appVersion = version
	}
	if commit != "" {
		appCommit = commit
	}
	if built != "" {
		appBuilt = built
	}
}

// Build اطلاعات نسخه‌ای جاری را برمی‌گرداند.
type Build struct {
	Version   string
	Commit    string
	Short     string
	Built     string
	GoVersion string
	Started   string
	Uptime    string
}

func BuildInfo() Build {
	short := appCommit
	if len(short) > 7 {
		short = short[:7]
	}
	return Build{
		Version:   VersionLabel(),
		Commit:    appCommit,
		Short:     short,
		Built:     appBuilt,
		GoVersion: runtime.Version(),
		Started:   appStarted.Format("2006-01-02 15:04"),
		Uptime:    humanUptime(time.Since(appStarted)),
	}
}

// VersionLabel نسخهٔ نمایشی را به commit جاری گره می‌زند تا هر build قابل تشخیص باشد.
func VersionLabel() string {
	if appCommit != "" && appCommit != "local" {
		short := appCommit
		if len(short) > 7 {
			short = short[:7]
		}
		return appVersion + "-" + short
	}
	return appVersion
}

func humanUptime(d time.Duration) string {
	if d < time.Minute {
		return "کمتر از یک دقیقه"
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	switch {
	case days > 0:
		return itoa(days) + " روز و " + itoa(hours) + " ساعت"
	case hours > 0:
		return itoa(hours) + " ساعت و " + itoa(mins) + " دقیقه"
	default:
		return itoa(mins) + " دقیقه"
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}
