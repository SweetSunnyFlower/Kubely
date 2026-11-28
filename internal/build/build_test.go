package build

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskRunKeepsUserInputOutOfScripts(t *testing.T) {
	r := Request{Namespace: "b", Name: "kubely-build-1", CloneURL: "https://x/$(evil)", Ref: "abc;rm -rf /", Image: "h/p/a:1"}
	raw, _ := json.Marshal(taskRun(r, Images{Git: "git", Kaniko: "kaniko"}))
	s := string(raw)
	if strings.Contains(s, "evil") || strings.Contains(s, "rm -rf") || strings.Contains(s, "h/p/a:1") {
		t.Fatalf("user input leaked into TaskRun spec: %s", s)
	}
	if !strings.Contains(s, `"secretKeyRef":{"key":"CLONE_URL","name":"kubely-build-1"}`) {
		t.Fatal("expected env from secret")
	}
}

func TestDockerConfig(t *testing.T) {
	var m map[string]map[string]map[string]string
	if err := json.Unmarshal(dockerConfig("h.io", "u", "p"), &m); err != nil || m["auths"]["h.io"]["auth"] != "dTpw" {
		t.Fatalf("bad docker config: %v %v", m, err)
	}
}
