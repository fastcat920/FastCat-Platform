package control

import (
	"errors"
	"fastcat.local/platform/internal/strictjson"
	"os"
	"os/exec"
	"path/filepath"
)

// LoadLegacyRuntime only accepts an operator-controlled, read-only directory.
// No executable paths or node credentials come from uploaded database dumps.
func (b *FCBoardBridge) LoadLegacyRuntime(dir string) error {
	invalid := errors.New("invalid FCBoard runtime directory or credentials")
	if !filepath.IsAbs(dir) {
		return invalid
	}
	var cfg struct {
		KeyID  string                    `json:"key_id"`
		Key    []byte                    `json:"key"`
		Nodes  map[int64]FCBoardNodeLink `json:"nodes"`
		Accept bool                      `json:"accept_old_links"`
	}
	php, e := exec.LookPath("php")
	if e != nil || !filepath.IsAbs(php) {
		return invalid
	}
	for _, name := range []string{
		"FC-Board/app/Protocols/FastCatV1.php", "FC-Board/app/Protocols/ClashMeta.php",
		"FC-Board/app/Services/FastCatSubscriptionCipher.php", "FC-Board/app/Services/FastCatAutoGrants.php",
		"FC-Board/app/Services/NodeEntryPoolService.php", "FC-Board/app/Services/NodeSecurity/UaClassifierService.php",
		"FC-Board/app/Utils/Helper.php", "FC-Board/resources/rules/default.clash.yaml",
		"FC-Board/vendor/symfony/yaml/Yaml.php", "FC-Board/vendor/symfony/deprecation-contracts/function.php",
	} {
		info, e := os.Stat(filepath.Join(dir, name))
		if e != nil || !info.Mode().IsRegular() {
			return invalid
		}
	}
	raw, e := os.ReadFile(filepath.Join(dir, "runtime.json"))
	if e != nil || strictjson.Decode(raw, &cfg, 16<<20) != nil || !fcName.MatchString(cfg.KeyID) || len(cfg.Key) != 32 || cfg.Nodes == nil {
		return invalid
	}
	for id, l := range cfg.Nodes {
		v, e := strictjson.Value(l.Config, 1<<20)
		m, ok := v.(map[string]any)
		if id < 1 || !fcName.MatchString(l.Source) || !fcHash.MatchString(l.TokenHash) || e != nil || !ok || m["protocol"] == nil || m["base_config"] == nil || m["server_port"] == nil || m["tls_settings"] == nil {
			return invalid
		}
	}
	b.Renderer = &FCBoardRenderer{PHP: php, Library: filepath.Join(dir, "FC-Board"), KeyID: cfg.KeyID, Key: cfg.Key, Slots: make(chan struct{}, 4)}
	b.NodeLinks = cfg.Nodes
	b.AcceptOldLinks = cfg.Accept
	return nil
}
