package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/comfuzio/thermopylae-os/internal/compile"
	"github.com/comfuzio/thermopylae-os/internal/config"
)

const conf = `{"version":1,"ports":[{"name":"wan1","mac":"02:00:00:00:00:01","role":"wan"},{"name":"lan1","mac":"02:00:00:00:00:02","role":"lan","network":"lan"}],
 "networks":[{"name":"lan","vlan":10,"address":"10.0.10.1/24","management":true}],"wans":[{"port":"wan1","path":1,"addressing":"dhcp"}],"wireguard":[{"name":"home"}]}`

// After an update, the files in a generation are those of the version before.
func TestLoadAfterUpdate(t *testing.T) {
	c, err := config.Parse([]byte(conf))
	if err != nil {
		t.Fatal(err)
	}
	s := Store{Dir: t.TempDir()}
	n, err := s.Write(c)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Dir, "gen", "1")
	old := []byte("# rules of the version before, for thm-wg")
	if err := os.WriteFile(filepath.Join(dir, "ruleset.nft"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Load(n); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("a changed file: %v", err)
	}
	var sums map[string]string
	b, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err := json.Unmarshal(b, &sums); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(old)
	sums["ruleset.nft"] = hex.EncodeToString(sum[:])
	b, _ = json.Marshal(sums)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	got, files, err := s.Load(n)
	if err != nil {
		t.Fatal(err)
	}
	if string(files["ruleset.nft"]) != compile.Ruleset(got) {
		t.Error("the rules of the version before are used")
	}
}
