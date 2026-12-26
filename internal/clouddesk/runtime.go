package clouddesk

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The CLI adapter is part of the platform binary, independent of the source
// project and of any website or other service installed on the host.
//
//go:embed runtime/*.php runtime/*.json
var code embed.FS

const actions = `
 overview account.save account.verify account.delete billing regions network.catalog network.create
 server.options instances.count security.groups security.group.create security.group.template
 security.rules security.rule.edit instance.blueprint instance.quote instance.create
 instance.reinstall instances instance.renew.quote instance.renew.submit instance.refund.quote
 instance.refund.submit instance.renewal instance.action buckets objects object.impact object.upload
 object.delete object.download cf.zones cf.records cf.test cf.save cf.delete dns.list dns.save
 dns.delete gtm.list gtm.detail gtm.pools gtm.addresses gtm.monitors gtm.action gtm.catalog
 gtm.options gtm.resource gtm.references gtm.history gtm.preview target.save target.delete
 target.test template.delete template.save plan.save config.diff config.save config.clone
 config.delete config.settings config.preview config.publish config.retry config.check
 config.signing.check config.signing.import ssl.list ssl.add ssl.edit ssl.check ssl.remove
 notify.center notify.detail notify.source.save notify.source.delete notify.source.rotate notify.source.access notify.process
 notify.list notify.channel.save notify.channel.delete notify.verify notify.test notify.retry
`

var allowed = func() map[string]bool {
	m := map[string]bool{}
	for _, a := range strings.Fields(actions) {
		m[a] = true
	}
	return m
}()

func Allowed(action string) bool { return allowed[action] }

type Fault struct {
	Status  int             `json:"-"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

func (f *Fault) Error() string { return "cloud_request" }

type frame struct {
	Op    string          `json:"op"`
	Value json.RawMessage `json:"value"`
	Fault
	// Decode status separately; service response codes are never client auth errors.
	HTTP int `json:"status"`
}

var slots = make(chan struct{}, 3)
var errAdapter = errors.New("cloud runtime unavailable")

func phpPath() (string, error) {
	if path := os.Getenv("FCP_CLOUD_PHP"); path != "" {
		if !filepath.IsAbs(path) {
			return "", errAdapter
		}
		return path, nil
	}
	return exec.LookPath("php")
}

// Execute runs one fixed program. Input and derived credentials only cross
// anonymous pipes, never arguments, environment variables or temporary files.
func Execute(ctx context.Context, db *pgxpool.Pool, secret []byte, actor, action string, input json.RawMessage) (json.RawMessage, error) {
	if !Allowed(action) {
		return nil, errProtocol
	}
	return execute(ctx, db, secret, actor, action, input)
}

// Discovery is internal only. Do not expose the raw upload operation via Allowed.
func Discovery(ctx context.Context, db *pgxpool.Pool, secret []byte, input json.RawMessage) (json.RawMessage, error) {
	return execute(ctx, db, secret, "system", "system.discovery", input)
}
func execute(ctx context.Context, db *pgxpool.Pool, secret []byte, actor, action string, input json.RawMessage) (json.RawMessage, error) {
	if len(secret) < 32 || !json.Valid(input) {
		return nil, errProtocol
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	bin, err := phpPath()
	if err != nil {
		return nil, &Fault{Status: 503, Message: "请为平台配置 PHP 8.2 或更高版本的命令行运行环境"}
	}
	dir, err := os.MkdirTemp("", "fcp-cloud-")
	if err != nil {
		return nil, errAdapter
	}
	defer os.RemoveAll(dir)
	bundle, err := fs.Sub(code, "runtime")
	if err != nil || os.CopyFS(dir, bundle) != nil {
		return nil, errAdapter
	}
	// The subprocess has no access to the platform's environment. No cloud
	// operation can choose an executable, script, extension or working directory.
	cmd := exec.CommandContext(ctx, bin, "-d", "display_errors=0", "-d", "log_errors=0", "-d", "memory_limit=512M", "-d", "opcache.enable_cli=0", "-d", "allow_url_fopen=0", "-d", "disable_functions=exec,system,passthru,shell_exec,popen,proc_open,pcntl_exec", "-f", "bridge.php")
	cmd.Dir = dir
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC", "PATH=/usr/local/bin:/usr/bin:/bin"}
	to, err := cmd.StdinPipe()
	if err != nil {
		return nil, errAdapter
	}
	defer to.Close()
	from, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errAdapter
	}
	defer from.Close()
	aead, err := protector(derive(secret, "document"))
	if err != nil {
		return nil, err
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	session := stateSession{db: conn, aead: aead, locks: map[string]bool{}}
	defer session.close()
	if err = cmd.Start(); err != nil {
		return nil, errAdapter
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	out := json.NewEncoder(to)
	out.SetEscapeHTML(false)
	if err = out.Encode(map[string]any{"key": derive(secret, "adapters"), "actor": actor, "action": action, "input": input}); err != nil {
		return nil, errAdapter
	}
	result, err := session.serve(ctx, from, out)
	if err != nil {
		return nil, err
	}
	_ = to.Close()
	if cmd.Wait() != nil {
		return nil, errAdapter
	}
	return result, nil
}

func (s *stateSession) serve(ctx context.Context, r io.Reader, out *json.Encoder) (json.RawMessage, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 32<<10), 52<<20)
	for scanner.Scan() {
		var msg frame
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			return nil, errProtocol
		}
		switch msg.Op {
		case "result":
			if s.tx != nil || len(msg.Value) == 0 {
				return nil, errProtocol
			}
			return msg.Value, nil
		case "error":
			msg.Status = msg.HTTP
			switch msg.Status {
			case 400, 404, 409, 413, 422, 429, 503:
			default:
				msg.Status = 422
			}
			return nil, &msg.Fault
		}
		value, err := s.exchange(ctx, msg.Op, msg.Value)
		if err != nil {
			return nil, err
		}
		if out.Encode(value) != nil {
			return nil, errAdapter
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, errAdapter
}

// Tick avoids launching an interpreter when there is no due certificate or
// delivery. The worker checks a single certificate per run and retries sends.
func Tick(ctx context.Context, db *pgxpool.Pool, secret []byte) error {
	var due bool
	err := db.QueryRow(ctx, "SELECT next_check>0 AND next_check<=$1 FROM cloud_desk WHERE singleton", time.Now().Unix()).Scan(&due)
	if err != nil || !due {
		return err
	}
	_, err = execute(ctx, db, secret, "system", "ssl.tick", json.RawMessage("{}"))
	return err
}
