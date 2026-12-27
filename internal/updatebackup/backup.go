// Package updatebackup creates and checks private PostgreSQL custom-format
// backups. Callers are responsible for quiescing writers before creating a
// backup and for retaining it outside directories writable by the application.
package updatebackup

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

var roleName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

type Options struct {
	DatabaseURL string
	// Role must have BYPASSRLS and permission to read all data. An insufficient
	// role makes pg_dump fail rather than creating a row-filtered backup.
	Role      string
	Directory string
	PgDump    string
	PgRestore string
}

// connectionEnv translates a deliberately limited URI format into libpq
// environment variables. The password is never placed in a process argument.
// Unknown or repeated URI parameters are rejected, not silently ignored.
func connectionEnv(raw string) ([]string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Opaque != "" || u.Fragment != "" {
		return nil, errors.New("invalid database URI")
	}
	if u.User == nil || u.User.Username() == "" {
		return nil, errors.New("database URI requires a user")
	}
	db := strings.TrimPrefix(u.Path, "/")
	if db == "" || strings.Contains(db, "/") {
		return nil, errors.New("database URI requires a database name")
	}
	env := []string{"PATH=/usr/bin:/bin", "LANG=C", "PGDATABASE=" + db, "PGUSER=" + u.User.Username(), "PGCONNECT_TIMEOUT=10", "PGAPPNAME=omegaform-backup"}
	if p, ok := u.User.Password(); ok {
		env = append(env, "PGPASSWORD="+p)
	}
	host := u.Hostname()
	port := u.Port()
	params := u.Query()
	// url.Values silently drops invalid encodings, so reparse and check errors.
	if params, err = url.ParseQuery(u.RawQuery); err != nil {
		return nil, errors.New("invalid database URI query")
	}
	mapping := map[string]string{"sslmode": "PGSSLMODE", "sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY", "sslcrl": "PGSSLCRL", "target_session_attrs": "PGTARGETSESSIONATTRS", "channel_binding": "PGCHANNELBINDING"}
	for key, vals := range params {
		if len(vals) != 1 || vals[0] == "" {
			return nil, errors.New("duplicate or empty database URI option")
		}
		switch key {
		case "host":
			if host != "" {
				return nil, errors.New("duplicate database host")
			}
			host = vals[0]
		case "port":
			if port != "" {
				return nil, errors.New("duplicate database port")
			}
			port = vals[0]
		default:
			name, ok := mapping[key]
			if !ok {
				return nil, fmt.Errorf("unsupported database URI option: %s", key)
			}
			env = append(env, name+"="+vals[0])
		}
	}
	if host == "" {
		return nil, errors.New("database URI requires a host")
	}
	env = append(env, "PGHOST="+host)
	if port != "" {
		env = append(env, "PGPORT="+port)
	}
	for _, v := range env {
		if strings.ContainsRune(v, '\x00') {
			return nil, errors.New("invalid database URI")
		}
	}
	return env, nil
}

// Create writes a private, checked custom-format backup. The backup is only
// published after both pg_dump and a full pg_restore-to-SQL read succeed.
// No SQL is executed during verification. It returns the final path.
func Create(ctx context.Context, o Options) (string, error) {
	return create(ctx, o, verifyRole)
}

func verifyRole(ctx context.Context, dsn, role string) error {
	database, err := sql.Open("postgres", dsn)
	if err != nil {
		return errors.New("cannot open database for backup role verification")
	}
	defer database.Close()
	var bypass, member bool
	err = database.QueryRowContext(ctx, `SELECT (rolbypassrls OR rolsuper), pg_has_role(current_user, oid, 'MEMBER') FROM pg_roles WHERE rolname = $1`, role).Scan(&bypass, &member)
	if err != nil || !bypass || !member {
		return errors.New("backup role is unavailable, is not granted, or cannot bypass row security")
	}
	return nil
}

func create(ctx context.Context, o Options, checkRole func(context.Context, string, string) error) (string, error) {
	env, err := connectionEnv(o.DatabaseURL)
	if err != nil {
		return "", err
	}
	if !roleName.MatchString(o.Role) {
		return "", errors.New("invalid backup role")
	}
	if !filepath.IsAbs(o.Directory) || !filepath.IsAbs(o.PgDump) || !filepath.IsAbs(o.PgRestore) {
		return "", errors.New("backup paths must be absolute")
	}
	dirInfo, err := os.Lstat(o.Directory)
	if err != nil {
		return "", err
	}
	stat, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || !dirInfo.IsDir() || dirInfo.Mode().Perm()&0077 != 0 || stat.Uid != uint32(os.Geteuid()) {
		return "", errors.New("backup directory must be private and owned by the worker")
	}
	if err := checkRole(ctx, o.DatabaseURL, o.Role); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(o.Directory, ".backup-*.partial")
	if err != nil {
		return "", err
	}
	tempName := tmp.Name()
	defer func() { tmp.Close(); os.Remove(tempName) }()
	if err = tmp.Chmod(0600); err != nil {
		return "", err
	}
	dump := exec.CommandContext(ctx, o.PgDump, "--format=custom", "--no-password", "--lock-wait-timeout=30s", "--role="+o.Role)
	dump.Env = env
	dump.Stdout = tmp
	// Do not relay stderr: it can include database names or sensitive SQL.
	if err = dump.Run(); err != nil {
		return "", fmt.Errorf("database dump failed: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		return "", err
	}
	if err = tmp.Close(); err != nil {
		return "", err
	}
	restore := exec.CommandContext(ctx, o.PgRestore, "--file=-", tempName)
	restore.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	if err = restore.Run(); err != nil {
		return "", fmt.Errorf("backup verification failed: %w", err)
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	var nonce [12]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", err
	}
	final := filepath.Join(o.Directory, "omegaform-"+time.Now().UTC().Format("20060102T150405Z")+"-"+hex.EncodeToString(nonce[:])+".dump")
	// Linking instead of renaming guarantees an existing backup is never replaced.
	if err = os.Link(tempName, final); err != nil {
		return "", err
	}
	if err = os.Remove(tempName); err != nil {
		os.Remove(final)
		return "", err
	}
	d, err := os.Open(o.Directory)
	if err != nil {
		os.Remove(final)
		return "", err
	}
	defer d.Close()
	if err = d.Sync(); err != nil {
		os.Remove(final)
		return "", err
	}
	return final, nil
}
