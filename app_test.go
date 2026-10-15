package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testApp(t *testing.T) *App {
	t.Helper()
	return &App{Mode: "demo", Dir: t.TempDir(), AllowWrites: true}
}
func messageAction() Action {
	return Action{Kind: "send_message", ThreadID: "demo-trip", Body: "Your pickup instructions are ready.", Key: "test-message-001"}
}
func draft(t *testing.T, a *App, x Action) Draft {
	t.Helper()
	v, e := a.preview(x)
	if e != nil {
		t.Fatal(e)
	}
	return v.(Draft)
}
func approved(t *testing.T, a *App, d Draft) Draft {
	t.Helper()
	v, e := a.approve(d.ID, digest(d))
	if e != nil {
		t.Fatal(e)
	}
	return v.(Draft)
}
func TestMessageApprovalAndIdempotency(t *testing.T) {
	a := testApp(t)
	d := draft(t, a, messageAction())
	if _, e := a.execute(d.ID); e == nil {
		t.Fatal("unapproved executed")
	}
	approved(t, a, d)
	a.AllowWrites = false
	if _, e := a.execute(d.ID); e == nil {
		t.Fatal("read-only executed")
	}
	a.AllowWrites = true
	v, e := a.execute(d.ID)
	if e != nil {
		t.Fatal(e)
	}
	again, e := a.execute(d.ID)
	if e != nil || digest(v) != digest(again) {
		t.Fatal("retry not idempotent", e)
	}
	page, e := a.list("messages", Query{ThreadID: "demo-trip"})
	if e != nil || page.(Page).Total != 2 {
		t.Fatal(page, e)
	}
	x := messageAction()
	x.Body = "Changed"
	if _, e := a.preview(x); e == nil {
		t.Fatal("key collision accepted")
	}
	b, e := os.ReadFile(filepath.Join(a.Dir, "state.json"))
	if e != nil {
		t.Fatal(e)
	}
	var s State
	json.Unmarshal(b, &s)
	if len(s.Audit) != 3 {
		t.Fatal(s.Audit)
	}
	audit, _ := json.Marshal(s.Audit)
	if strings.Contains(string(audit), x.Body) || strings.Contains(string(audit), "pickup") {
		t.Fatal("audit leaked message body")
	}
}
func TestStaleAndExpiredDrafts(t *testing.T) {
	for _, reason := range []string{"state", "expiry", "account"} {
		t.Run(reason, func(t *testing.T) {
			a := testApp(t)
			d := approved(t, a, draft(t, a, messageAction()))
			_, e := a.transaction(func(s *State) (any, bool, error) {
				switch reason {
				case "state":
					s.Bookings[0].Status = "cancelled"
				case "expiry":
					d.Expires = time.Now().Add(-time.Minute)
					s.Drafts[d.ID] = d
				case "account":
					d.Account = "other"
					s.Drafts[d.ID] = d
				}
				return nil, true, nil
			})
			if e != nil {
				t.Fatal(e)
			}
			if _, e = a.execute(d.ID); e == nil {
				t.Fatal("unsafe execute")
			}
		})
	}
}
func TestBlocksAndEnquiry(t *testing.T) {
	a := testApp(t)
	start := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	x := Action{Kind: "add_block", CarID: "demo-car", Start: start, End: start.Add(2 * time.Hour), Key: "block-0001"}
	d := approved(t, a, draft(t, a, x))
	v, e := a.execute(d.ID)
	if e != nil {
		t.Fatal(e)
	}
	x.Key = "block-0002"
	if _, e = a.preview(x); e == nil {
		t.Fatal("overlap accepted")
	}
	rem := Action{Kind: "remove_block", CarID: "demo-car", BlockID: v.(Draft).Result, Key: "remove-0001"}
	d = approved(t, a, draft(t, a, rem))
	if _, e = a.execute(d.ID); e != nil {
		t.Fatal(e)
	}
	p, _ := a.list("blocks", Query{})
	if p.(Page).Total != 0 {
		t.Fatal("block not removed")
	}
	msg := messageAction()
	msg.ThreadID = "demo-enquiry"
	msg.Key = "enquiry-001"
	d = approved(t, a, draft(t, a, msg))
	if _, e = a.execute(d.ID); e != nil {
		t.Fatal(e)
	}
}
func TestValidationAndPagination(t *testing.T) {
	a := testApp(t)
	for _, q := range []Query{{Offset: -1}, {Limit: 101}, {Since: "yesterday"}} {
		if _, e := a.list("messages", q); e == nil {
			t.Fatal("invalid query accepted")
		}
	}
	v, e := a.list("messages", Query{Limit: 1})
	if e != nil || !v.(Page).HasMore || v.(Page).NextOffset != 1 {
		t.Fatal(v, e)
	}
	v, e = a.list("messages", Query{Offset: 999})
	if e != nil || len(v.(Page).Items) != 0 {
		t.Fatal(v, e)
	}
	x := messageAction()
	x.ThreadID = "missing"
	if _, e = a.preview(x); e == nil {
		t.Fatal("unknown thread accepted")
	}
	s := seed()
	b := s.Bookings[0]
	if e = validate(&s, Action{Kind: "add_block", CarID: b.CarID, Start: b.Start, End: b.End, Key: "collision"}); e == nil {
		t.Fatal("booking conflict accepted")
	}
	x = messageAction()
	x.Body = " "
	if _, e = a.preview(x); e == nil {
		t.Fatal("empty body accepted")
	}
	if _, e = a.call("drivelah_preview_action", []byte(`{"kind":"send_message","unexpected":true}`)); e == nil {
		t.Fatal("unknown field accepted")
	}
}
func TestFailClosedAndLocks(t *testing.T) {
	a := testApp(t)
	a.Mode = "live"
	if _, e := a.list("bookings", Query{}); e == nil {
		t.Fatal("live unexpectedly enabled")
	}
	if _, e := os.Stat(filepath.Join(a.Dir, "state.json")); !os.IsNotExist(e) {
		t.Fatal("live created demo state")
	}
	a.Mode = "demo"
	if e := os.WriteFile(filepath.Join(a.Dir, "lock"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := a.preview(messageAction()); e == nil {
		t.Fatal("ignored process lock")
	}
}
func TestMCPProcess(t *testing.T) {
	if os.Getenv("DRIVELAH_TEST_PROCESS") != "1" {
		return
	}
	a := &App{Mode: "demo", Dir: os.Getenv("DRIVELAH_TEST_DIR")}
	if e := server(a).Run(context.Background(), &mcp.StdioTransport{}); e != nil {
		os.Exit(2)
	}
	os.Exit(0)
}
func TestMCPStdioEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMCPProcess$")
	cmd.Env = append(os.Environ(), "DRIVELAH_TEST_PROCESS=1", "DRIVELAH_TEST_DIR="+t.TempDir())
	client := mcp.NewClient(&mcp.Implementation{Name: "san-test", Version: "1"}, nil)
	session, e := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	list, e := session.ListTools(ctx, &mcp.ListToolsParams{})
	if e != nil {
		t.Fatal(e)
	}
	if len(list.Tools) != 12 {
		t.Fatalf("tools=%d", len(list.Tools))
	}
	for _, tool := range list.Tools {
		if strings.Contains(tool.Name, "approve") && tool.Name != "drivelah_execute_approved" {
			t.Fatal("approval exposed")
		}
	}
	for _, name := range []string{"drivelah_status", "drivelah_list_bookings", "drivelah_list_enquiries", "drivelah_list_messages", "drivelah_list_blocks"} {
		r, e := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
	}
	r, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "drivelah_preview_action", Arguments: messageAction()})
	if e != nil || r.IsError {
		t.Fatal(r, e)
	}
	r, e = session.CallTool(ctx, &mcp.CallToolParams{Name: "drivelah_execute_approved", Arguments: map[string]any{"id": "not-approved"}})
	if e != nil || !r.IsError {
		t.Fatal("unsafe MCP execution", r, e)
	}
}
func TestEnvDoesNotExecuteOrOverwrite(t *testing.T) {
	t.Setenv("DRIVELAH_USERNAME", "existing")
	t.Setenv("DRIVELAH_PASSWORD", "")
	path := filepath.Join(t.TempDir(), ".env")
	if e := os.WriteFile(path, []byte("DRIVELAH_USERNAME=other\nDRIVELAH_PASSWORD='$(not-a-command)'\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := loadEnv(path); e != nil {
		t.Fatal(e)
	}
	if os.Getenv("DRIVELAH_USERNAME") != "existing" || os.Getenv("DRIVELAH_PASSWORD") != "" {
		t.Fatal("overrode environment")
	}
}
