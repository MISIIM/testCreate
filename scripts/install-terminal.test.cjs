'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');

const root = path.resolve(__dirname, '..');
const source = fs.readFileSync(path.join(root, 'install.sh'), 'utf8');
const persian = /[\u0600-\u06ff]/u;

function run(script, args, env = {}) {
  return spawnSync('/bin/bash', [script, ...args], { encoding: 'utf8', timeout: 10000, env: { ...process.env, LC_ALL: 'C.UTF-8', ...env } });
}
function englishOutput(result) {
  assert.ifError(result.error);
  const text = result.stdout + result.stderr;
  assert.doesNotMatch(text, persian, text);
  return text;
}
function fixture(t, settings = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'omegaform-install-test-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const bin = path.join(dir, 'fake-bin');
  const app = path.join(dir, 'app');
  const config = path.join(dir, 'config');
  const repo = path.join(dir, 'repo');
  for (const p of [bin, app, config, path.join(repo, '.git')]) fs.mkdirSync(p, { recursive: true });
  const writeExec = (name, content) => fs.writeFileSync(path.join(bin, name), '#!/bin/bash\nset -e\n' + content + '\n', { mode: 0o755 });
  writeExec('id', 'if [ "$1" = "-u" ]; then echo "${FAKE_UID:-0}"; else exit 1; fi');
  writeExec('git', 'case " $* " in *" pull "*) [ "${FAIL_PULL:-0}" != 1 ] || exit 1 ;; *" rev-parse "*) echo abc123 ;; esac');
  writeExec('go', `if [ "$1" = version ]; then echo 'go version go1.23.9 linux/amd64'; exit; fi
    [ "${'${FAIL_BUILD:-0}'}" != 1 ] || exit 1
    while [ "$#" -gt 0 ]; do if [ "$1" = -o ]; then shift; out="$1"; break; fi; shift; done
    printf '#!/bin/bash\\necho "omegaform 0.4.18 (abc123) new"\\n' > "$out"
    chmod +x "$out"`);
  writeExec('systemctl', 'exit 0');
  writeExec('ss', 'exit 0');
  writeExec('sleep', 'exit 0');
  writeExec('journalctl', 'echo "Example service log"');
  writeExec('curl', `if [ "${'${FAIL_HEALTH:-0}'}" = 1 ]; then
    count=0; [ ! -f "$COUNT_FILE" ] || count=$(cat "$COUNT_FILE"); count=$((count+1)); echo "$count" > "$COUNT_FILE"; [ "$count" -gt 40 ] || exit 1
    fi
    echo 200`);
  fs.writeFileSync(path.join(app, 'omegaform'), '#!/bin/bash\necho "omegaform 0.0.1 (old123) old"\n', { mode: 0o755 });
  fs.writeFileSync(path.join(config, 'env'), '# فارسی: do not display comments\nAPP_BASE_URL=https://example.test\nAPP_SECRET=TEST_PASSWORD_983721\nDATABASE_URL=postgres://user:TEST_PASSWORD_983721@host/db\n');
  fs.writeFileSync(path.join(repo, 'VERSION'), '0.4.18\n');
  fs.writeFileSync(path.join(repo, 'go.mod'), 'module test\n');
  const edited = source.replace('DIRECTORY="/opt/omegaform"', `DIRECTORY="${app}"`)
    .replace('CONFIG_DIR="/etc/omegaform"', `CONFIG_DIR="${config}"`)
    .replace('DATA_DIR="/var/lib/omegaform"', `DATA_DIR="${dir}/data"`);
  assert.notEqual(edited, source);
  const script = path.join(repo, 'install.sh'); fs.writeFileSync(script, edited, { mode: 0o755 });
  const env = { PATH: `${bin}:/usr/bin:/bin`, COUNT_FILE: path.join(dir, 'count'), ...settings };
  return { dir, script, repo, app, env };
}

test('help, argument errors, and bootstrap privilege error are in English', t => {
  const help = run(path.join(root, 'install.sh'), ['--help']);
  assert.equal(help.status, 0); assert.match(englishOutput(help), /Options:/);
  const invalid = run(path.join(root, 'install.sh'), ['--not-an-option']);
  assert.notEqual(invalid.status, 0); assert.match(englishOutput(invalid), /Unknown option/);
  const phone = run(path.join(root, 'install.sh'), ['--admin-phone', '123', '--dry-run']);
  assert.notEqual(phone.status, 0); assert.match(englishOutput(phone), /Invalid super administrator phone/);
  const f = fixture(t, { FAKE_UID: '1001' });
  const bootstrap = run(path.join(root, 'vps-install.sh'), ['--help'], f.env);
  assert.notEqual(bootstrap.status, 0); assert.match(englishOutput(bootstrap), /Run as root/);
});

test('update success displays English and installs only the built binary', t => {
  const f = fixture(t); const result = run(f.script, ['--update'], f.env);
  assert.equal(result.status, 0, result.stderr); const text = englishOutput(result);
  for (const phrase of ['Updating OmegaForm', 'Fetching latest changes', 'Building binary', 'Restarting and checking health', 'Healthy: version']) assert.match(text, new RegExp(phrase));
  assert.match(fs.readFileSync(path.join(f.app, 'omegaform'), 'utf8'), /0\.4\.18/);
  assert.match(fs.readFileSync(path.join(f.app, '.omegaform.previous'), 'utf8'), /0\.0\.1/);
});

test('failed update restores the previous binary and prints English diagnostics', t => {
  const f = fixture(t, { FAIL_HEALTH: '1' }); const result = run(f.script, ['--update'], f.env);
  assert.notEqual(result.status, 0); const text = englishOutput(result);
  assert.match(text, /restoring the previous version/); assert.match(text, /Previous version \(0\.0\.1-old123\) restored/);
  assert.match(text, /Update failed/); assert.match(fs.readFileSync(path.join(f.app, 'omegaform'), 'utf8'), /0\.0\.1/);
});

test('failed pull stops before build; status hides stored comments and secrets', t => {
  const f = fixture(t, { FAIL_PULL: '1' }); const result = run(f.script, ['--update'], f.env);
  assert.notEqual(result.status, 0); assert.match(englishOutput(result), /git pull failed/);
  assert.match(fs.readFileSync(path.join(f.app, 'omegaform'), 'utf8'), /0\.0\.1/);
  const status = run(f.script, ['--status'], f.env); assert.equal(status.status, 0); const text = englishOutput(status);
  assert.match(text, /OmegaForm status/); assert.doesNotMatch(text, /TEST_PASSWORD_983721/);
});


test('phone normalization still accepts Persian digits', () => {
  const start = source.indexOf('norm_phone() {');
  const end = source.indexOf('\n# run:', start);
  assert.ok(start >= 0 && end > start);
  const script = source.slice(start, end) + '\nnorm_phone "$1"';
  const result = spawnSync('/bin/bash', ['-c', script, 'test', '۰۹۱۲۱۲۳۴۵۶۷'], { encoding: 'utf8', env: { ...process.env, LC_ALL: 'C.UTF-8' } });
  assert.equal(result.status, 0); assert.equal(result.stdout.trim(), '09121234567');
});

test('build failure leaves the previous executable untouched', t => {
  const f = fixture(t, { FAIL_BUILD: '1' }); const result = run(f.script, ['--update'], f.env);
  assert.notEqual(result.status, 0); assert.match(englishOutput(result), /Binary build failed/);
  assert.match(fs.readFileSync(path.join(f.app, 'omegaform'), 'utf8'), /0\.0\.1/);
});

test('dry-run and existing-password setup stay in English', t => {
  const f = fixture(t);
  const dry = run(f.script, ['--dry-run', '--no-firewall', '--no-caddy', '--source', f.repo], f.env);
  assert.equal(dry.status, 0, dry.stderr); const output = englishOutput(dry);
  assert.match(output, /OmegaForm - installer/); assert.match(output, /Installation complete/);
  fs.writeFileSync(path.join(f.app, 'omegaform'), `#!/bin/bash
case "$1" in
 -h) echo '-set-password -has-password -ensure-admin' ;;
 -has-password) echo yes ;;
 -ensure-admin) echo 'Super administrator role confirmed' ;;
 *) echo 'omegaform 0.4.18 (abc123) installed' ;;
esac
`, { mode: 0o755 });
  const admin = run(f.script, ['--set-admin-password', '--admin-phone', '09121234567'], f.env);
  assert.equal(admin.status, 0, admin.stderr); assert.match(englishOutput(admin), /existing password/);
});

test('already-current update skips rebuilding', t => {
  const f = fixture(t, { FAIL_BUILD: '1' });
  fs.writeFileSync(path.join(f.app, 'omegaform'), '#!/bin/bash\necho "omegaform 0.4.18 (abc123) current"\n', { mode: 0o755 });
  const result = run(f.script, ['--update'], f.env);
  assert.equal(result.status, 0); assert.match(englishOutput(result), /Already running version/);
  assert.equal(fs.existsSync(path.join(f.app, '.omegaform.previous')), false);
});
