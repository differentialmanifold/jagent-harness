package harness

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func readSkillZip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files, err := archiveFiles(z, "export.zip")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestAgentSkillFiles(t *testing.T) {
	f, ss := resourceFixture(t)
	d := deviceTest{f, t}
	user := d.browser("local")
	const endpoint = "personal/agents/agent_primary/skills"
	const path = "skills/report/SKILL.md"
	rev := d.request("GET", endpoint, user, nil, 200)["revision"]
	save := obj{"revision": rev, "path": path, "content": "# Generate reports"}
	next := d.request("POST", endpoint, user, save, 200)["revision"]
	d.request("POST", endpoint, user, save, 409)
	// A failed rename must leave both the original file and the revision intact.
	d.request("POST", endpoint, user, obj{"revision": next, "remove": []string{path}, "path": "skills/playwright-cli/report.py", "content": "x"}, 400)
	script := strings.Repeat("print('hello')\n", 5000)
	next = d.request("POST", endpoint, user, obj{"revision": next, "path": "skills/report/scripts/report.py", "content": script}, 200)["revision"]
	status, raw := f.call(t, "GET", endpoint+"/export", user, "")
	if status != 200 {
		t.Fatal(status)
	}
	files := readSkillZip(t, raw)
	if len(files) != 2 || files[path] != save["content"] || files["skills/report/scripts/report.py"] != script {
		t.Fatal("export must contain only the Agent's own files, intact")
	}
	d.request("POST", endpoint, user, obj{"revision": next, "remove": []string{path, "skills/report/scripts/report.py"}}, 200)
	for _, scope := range []string{"global", "agent-global", "project&sessionId=" + ss.ID} {
		d.request("PUT", "vfs/files?scope="+scope, user, obj{"path": path, "content": "x"}, 400)
	}
	for _, scope := range []string{"global", "agent-global"} {
		d.request("GET", "mcp/config?scope="+scope, user, nil, 400)
	}
}

func TestRunnerSkillFiles(t *testing.T) {

	f, ss := resourceFixture(t)
	d := deviceTest{f, t}
	user := d.browser("local")
	enroll := func(id, key string) map[string]string {
		secret := strings.Repeat(key, 64)
		user["X-Device-Secret"] = secret
		d.request("POST", "devices/enroll", user, testDescriptor(id), 200)
		return map[string]string{"Authorization": "Device " + secret}
	}
	desk, other := enroll("desk", "a"), enroll("other", "b")
	const endpoint = "personal/agents/agent_primary/skills"
	rev := d.request("GET", endpoint, user, nil, 200)["revision"]
	const script = "skills/report/scripts/start.sh"
	const doc = "skills/report/notes.md"
	const manifest = "skills/report/SKILL.md"
	long := strings.Repeat("report\n", 9000)
	for path, content := range map[string]string{
		manifest: "# Report", script: "echo private", doc: long, "skills/unselected/SKILL.md": "# Other",
	} {
		rev = d.request("POST", endpoint, user, obj{"revision": rev, "path": path, "content": content}, 200)["revision"]
	}
	dispatchSelection(t, f, ss, obj{"skills": []string{"report"}})
	j := job{Device: "desk", Request: submission{Session: ss.ID, Run: "run1"}}
	if _, err := f.db.Exec("INSERT INTO harness_runs(owner,id,session,device_id,phase,cancelled,job,response,pending,started_at) VALUES('local','run1',$1,'desk','CLAIMED',false,$2,'','',0)", ss.ID, jsonString(j)); err != nil {
		t.Fatal(err)
	}
	const download = "device/runs/run1/skills"
	d.request("GET", download, other, nil, 403)
	status, raw := f.call(t, "GET", download, desk, "")
	if status != 200 {
		t.Fatal(status, string(raw))
	}
	files := readSkillZip(t, raw)
	if len(files) != 3 || files[script] != "echo private" || files[doc] != long {
		t.Fatal("unexpected grant")
	}
	res, err := f.s.projectResources(t.Context(), "local", ss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want, err := skillArchiveDigest(res.files); err != nil || want != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		t.Fatal("digest mismatch", err)
	}
	for _, path := range []string{script, doc, manifest} {
		v, err := f.s.serverTool(t.Context(), "local", j, call{Name: "skill", Arguments: obj{"path": path}})
		if err != nil {
			t.Fatal(err)
		}
		if path == manifest {
			if v != "# Report" {
				t.Fatal("missing inline manifest")
			}
			continue
		}
		ref, ok := v.(obj)
		if !ok || ref["content"] != nil || ref["runnerPath"] != "$JAGENT_SKILLS_DIR/"+strings.TrimPrefix(path, "skills/") {
			t.Fatal("expected a file reference")
		}
		if path == doc {
			page, err := f.s.readOutput(t.Context(), "local", j, obj{"outputId": ref["outputId"], "offset": 45000, "limit": 64})
			if err != nil || page.(obj)["content"] != long[45000:45064] {
				t.Fatal("could not page through the original file", err)
			}
		}
	}
	toggleResource(t, f, "skill", "report", false)
	status, raw = f.call(t, "GET", download, desk, "")
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if status != 200 || err != nil || len(z.File) != 0 {
		t.Fatal("revoked grant still included", err)
	}
	if _, err := f.db.Exec("UPDATE harness_runs SET cancelled=true WHERE id='run1'"); err != nil {
		t.Fatal(err)
	}
	d.request("GET", download, desk, nil, 403)
}

func TestComputerUseSkill(t *testing.T) {
	f, ss := resourceFixture(t)
	ctx := t.Context()
	files := func() map[string]file {
		t.Helper()
		res, err := f.s.projectResources(ctx, "local", ss.ID)
		if err != nil {
			t.Fatal(err)
		}
		return res.files
	}
	if len(files()) != 0 {
		t.Fatal("unrequested Skill")
	}
	dispatchSelection(t, f, ss, obj{"skills": []string{"computer-use"}})
	var buf bytes.Buffer
	if err := writeSkillsZip(&buf, files()); err != nil {
		t.Fatal(err)
	}
	archive := readSkillZip(t, buf.Bytes())
	for _, path := range []string{"SKILL.md", "scripts/cua.mjs", "scripts/install.mjs", "scripts/cua.json"} {
		if archive["skills/computer-use/"+path] == "" {
			t.Fatalf("missing %s", path)
		}
	}
	toggleResource(t, f, "skill", "computer-use", false)
	if len(files()) != 0 {
		t.Fatal("disabled Skill still staged")
	}
}
