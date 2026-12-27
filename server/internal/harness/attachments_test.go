package harness

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/model"
	"github.com/differentialmanifold/jagent-harness/server/internal/store"
)

func upload(name, text string) fileRef {
	return fileRef{Name: name, Type: "application/octet-stream", URL: "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString([]byte(text))}
}

func TestChatFileLifecycle(t *testing.T) {
	requests := make(chan string, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Messages []model.Message }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		requests <- messageText(q.Messages[len(q.Messages)-1])
		json.NewEncoder(w).Encode(obj{"choices": []obj{{"message": model.Message{Role: "assistant", Content: "OK"}}}})
	}))
	t.Cleanup(provider.Close)
	d := deviceTest{newAuthFixtureWithModel(t, model.Client{Config: model.Config{BaseURL: provider.URL, Model: "fixture", Window: 128000, Attempts: 1}, HTTP: provider.Client()}), t}
	headers := d.browser("local")
	const base = "personal/agents/agent_primary/conversations"
	session := str(d.request("POST", base, headers, obj{"title": "Files"}, 200), "sessionId")
	path := base + "/" + session
	const text = "Confidential test content 你好"
	file := upload("说明.txt", text)
	body := obj{"messageId": "files_1", "files": []fileRef{file}}
	sent := d.request("POST", path, headers, body, 200)
	meta := sent["files"].([]any)[0].(obj)
	id := str(meta, "id")
	if !validOutputID(id) || meta["size"] != float64(len(text)) || meta["name"] != file.Name || meta["url"] != nil {
		t.Fatal(meta)
	}
	select {
	case msg := <-requests:
		if !strings.Contains(msg, id) || !strings.Contains(msg, "tool_output") || strings.Contains(msg, "base64") || strings.Contains(msg, text) {
			t.Fatal(msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing message")
	}
	body["files"] = []obj{{"id": id}}
	retry := d.request("POST", path, headers, body, 200)
	if retry["runId"] != sent["runId"] {
		t.Fatal(retry)
	}
	other := str(d.request("POST", base, headers, obj{"title": "Other"}, 200), "sessionId")
	d.request("POST", base+"/"+other, headers, obj{"files": body["files"]}, 400)
	body["files"] = []fileRef{upload("new.txt", "changed")}
	d.request("POST", path, headers, body, 409)
	var count int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM harness_files").Scan(&count); err != nil || count != 1 {
		t.Fatal("unexpected upload after retry", count, err)
	}
	page := d.request("GET", path+"?view=chat", headers, nil, 200)
	if !strings.Contains(jsonString(page), id) || strings.Contains(jsonString(page), "base64") {
		t.Fatal(page)
	}
	download := "sessions/" + session + "/files/" + id
	status, b := d.call(t, "GET", download, headers, "")
	if status != 200 || string(b) != text {
		t.Fatal(status, string(b))
	}
	d.request("GET", "sessions/"+other+"/files/"+id, headers, nil, 404)
	if _, err := d.db.Exec("INSERT INTO harness_users(id,name,active,token_hash,created_at) VALUES('other','Other',true,'hash',0)"); err != nil {
		t.Fatal(err)
	}
	d.request("GET", download, d.browser("other"), nil, 404)
	j := job{Agent: primaryAgentID, Request: submission{Session: session}}
	args := obj{"outputId": id, "limit": 16}
	got, err := d.s.serverTool(t.Context(), "local", j, call{Name: "tool_output", Arguments: args})
	if err != nil || got.(obj)["content"] != text[:16] {
		t.Fatal(got, err)
	}
	j.Request.Session = other
	args["sessionId"] = session
	if _, err := d.s.readOutput(t.Context(), "local", j, args); err == nil {
		t.Fatal("file read outside the current conversation")
	}
}

func TestAttachmentAdmission(t *testing.T) {
	d := newAuthFixture(t)
	ctx := t.Context()
	for _, file := range []fileRef{
		upload("../unsafe", "data"), upload("a\\b", "data"), upload("a\nb", "data"), upload("empty", ""),
		{Name: "bad", Type: "text/plain", URL: "data:application/json;base64,WA=="},
		{Name: "bad", Type: "text/plain", URL: "data:text/plain;base64,!"},
		{Name: "bad", Type: "text/plain", URL: "https://example.org"},
		{ID: strings.Repeat("a", 64)},
	} {
		if err := store.Transaction(ctx, d.db, func(tx *sql.Tx) error { return prepareAttachments(ctx, tx, "local", "s", nil, []fileRef{file}) }); err == nil {
			t.Fatalf("accepted %+v", file)
		}
	}
	image := imageRef{URL: "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=="}
	big := upload("log", strings.Repeat("a", 10<<20))
	for _, files := range [][]fileRef{{big, big}, {big, big, big, big}} {
		if err := store.Transaction(ctx, d.db, func(tx *sql.Tx) error { return prepareAttachments(ctx, tx, "local", "s", []imageRef{image}, files) }); err == nil {
			t.Fatal("combined limit bypassed")
		}
	}
	var n int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM harness_files").Scan(&n); err != nil || n != 0 {
		t.Fatal("rejected files persisted", n, err)
	}
}

func TestForwardAndStageFile(t *testing.T) {
	d := deviceTest{newAuthFixture(t), t}
	ctx := t.Context()
	secret := strings.Repeat("s", 64)
	headers := map[string]string{"Authorization": "Bearer " + d.token, "X-Device-Secret": secret}
	auth := map[string]string{"Authorization": "Device " + secret}
	d.request("POST", "devices/enroll", headers, testDescriptor("desk"), 200)
	d.request("POST", "device/register", auth, testDescriptor("desk"), 200)
	files := []fileRef{upload("a.bin", "\x00abc")}
	if err := store.Transaction(ctx, d.db, func(tx *sql.Tx) error { return prepareAttachments(ctx, tx, "local", "chat", nil, files) }); err != nil {
		t.Fatal(err)
	}
	id := files[0].ID
	images, refs, err := resolveAttachments(ctx, d.db, "local", "chat", []string{id})
	if err != nil {
		t.Fatal(err)
	}
	j := job{Device: "desk", Request: submission{Session: "project", Run: "r"}}
	if _, err = d.db.Exec(`INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at)
		VALUES('local','r','project','desk','CLAIMED',false,$1,'','[]',0)`, jsonString(j)); err != nil {
		t.Fatal(err)
	}
	got, err := d.s.addInput(ctx, "local", "r", "in", "", images, refs)
	if err != nil || got.(obj)["status"] != "ACCEPTED" || refs[0] != files[0] {
		t.Fatal(got, err, refs)
	}
	d.request("POST", "runs/r/inputs", headers, obj{"inputId": "in", "files": []obj{{"id": id}}}, 200)
	if _, err = d.s.readOutput(ctx, "local", j, obj{"outputId": id}); err == nil {
		t.Fatal("read binary as text")
	}
	path := "device/runs/r/files/" + id
	d.request("GET", path, auth, nil, 404)
	pending := []call{{Name: "bash", Arguments: obj{"fileIds": []string{id}}}}
	if _, err = d.db.Exec("UPDATE harness_runs SET pending=$1 WHERE id='r'", jsonString(pending)); err != nil {
		t.Fatal(err)
	}
	status, b := d.call(t, "GET", path, auth, "")
	if status != 200 || string(b) != "\x00abc" {
		t.Fatal(status, string(b))
	}
	if _, err = d.db.Exec("UPDATE harness_runs SET cancelled=true WHERE id='r'"); err != nil {
		t.Fatal(err)
	}
	d.request("GET", path, auth, nil, 404)
	closed := d.request("POST", "runs/r/inputs", headers, obj{"files": []fileRef{upload("more", "hello")}}, 200)
	if closed["status"] != "REJECTED" {
		t.Fatal(closed)
	}
	var n int
	if err := d.db.QueryRow("SELECT COUNT(*) FROM harness_files WHERE session='project'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
