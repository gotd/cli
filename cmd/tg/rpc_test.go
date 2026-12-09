package main

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotd/td/tg"
)

func runRPCDiscovery(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	root := newRootCmd()
	root.SetOut(&buf)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"--config", filepath.Join(t.TempDir(), "missing.yaml"), cmdRPC}, args...))
	err := root.Execute()
	return buf.String(), err
}

func TestRPCDiscovery(t *testing.T) {
	raw, err := runRPCDiscovery(t, cmdList, "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Schema int      `json:"schema"`
		Data   []string `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	if out.Schema != 1 || !slices.IsSorted(out.Data) || len(slices.Compact(slices.Clone(out.Data))) != len(out.Data) {
		t.Fatal("expected unique, sorted method names in the CLI JSON envelope")
	}
	for _, name := range []string{"help.getConfig", "messages.search", "messages.sendMessage", "invokeWithLayer", "bots.sendCustomRequest"} {
		if !slices.Contains(out.Data, name) {
			t.Errorf("missing method %s", name)
		}
	}
	for _, name := range []string{"inputPeerSelf", "communityPeerRequest"} {
		if slices.Contains(out.Data, name) {
			t.Errorf("data constructor %s listed as method", name)
		}
	}
}

func TestRPCDescribe(t *testing.T) {
	raw, err := runRPCDiscovery(t, "describe", "messages.sendMessage", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Data rpcDescription `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	if out.Data.ID != tg.MessagesSendMessageRequestTypeID || out.Data.Layer != tg.Layer || out.Data.Name != "messages.sendMessage" {
		t.Fatalf("unexpected method identity: %+v", out.Data)
	}
	for _, field := range []rpcField{{"peer", "tg.InputPeerClass", false}, {"silent", "bool", true}} {
		if !slices.Contains(out.Data.Fields, field) {
			t.Errorf("missing field %+v", field)
		}
	}
	raw, err = runRPCDiscovery(t, "describe", "help.getConfig")
	if err != nil || !strings.Contains(raw, "help.getConfig#") {
		t.Fatalf("describe a zero-argument method: %q, %v", raw, err)
	}
	for _, name := range []string{"inputPeerSelf", "unknown.method"} {
		if _, err := runRPCDiscovery(t, "describe", name); err == nil {
			t.Errorf("describe accepted %s", name)
		}
	}
}
