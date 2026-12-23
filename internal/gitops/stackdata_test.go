package gitops

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	backup    = "2026-01-02T03:04:05Z/2026-01-02T03:05:00Z"
	oldAsked  = "RESTORE_ID=old\n"
	headAsked = "RESTORE_ID=head\n"
)

// withRestoreStep gives apps/shop a restore step at head, and back then if then.
func (h *stackHub) withRestoreStep(then bool) *stackHub {
	h.files[headCommit+":apps/shop/"+StackRequestFile] = headAsked
	h.recursive["shopHead"] = append(h.recursive["shopHead"], treeEntry{Path: StackRequestFile, Type: "blob", Mode: "100644", SHA: sp("asked-head")})
	if then {
		h.files[oldCommit+":apps/shop/"+StackRequestFile] = oldAsked
		h.recursive["shopOld"] = append(h.recursive["shopOld"], treeEntry{Path: StackRequestFile, Type: "blob", Mode: "100644", SHA: sp("asked-old")})
	}
	return h
}

// written maps what the last commit changes to its new blob, "" when deleted.
func (h *stackHub) written() map[string]string {
	out := map[string]string{}
	for _, e := range h.posted["/git/trees"][0]["tree"].([]any) {
		m := e.(map[string]any)
		sha, _ := m["sha"].(string)
		out[m["path"].(string)] = sha
	}
	return out
}

func TestAStackGoesBackWithItsData(t *testing.T) {
	h := newStackHub().withRestoreStep(true)
	g, merged := h.start(t)
	req := stackRequest()
	req.Backup = backup
	pr, err := g.RollBackStack(context.Background(), req)
	if err != nil || pr.Unmerged != "" || len(*merged) != 1 {
		t.Fatalf("%+v, %v, merged %v", pr, err, *merged)
	}
	if want := "clusterdeck/rollback-docker-testing-shop-head222-to-old1111-data"; pr.Branch != want {
		t.Errorf("branch = %s, want %s", pr.Branch, want)
	}
	got := h.written()
	if got["apps/shop/kustomization.yaml"] != "kust-v1" || got["apps/shop/"+StackRequestFile] != "posted-blob-1" {
		t.Errorf("wrote %v, want the old version and a request", got)
	}
	m := regexp.MustCompile(`^#[^\n]*\nRESTORE_ID=(\d{8}T\d{6}Z)\nRESTORE_AFTER=2026-01-02T03:04:05Z\nRESTORE_BEFORE=2026-01-02T03:05:00Z\nRESTORE_REQUESTED_AT=(\S+)\n$`).FindStringSubmatch(h.blobs["posted-blob-1"])
	if m == nil {
		t.Fatalf("request = %q", h.blobs["posted-blob-1"])
	}
	at, err := time.Parse(time.RFC3339, m[2])
	if err != nil || time.Since(at) > time.Minute || at.Format("20060102T150405Z") != m[1] {
		t.Errorf("asked at %s with id %s, want now for both", m[2], m[1])
	}
	pull := h.posted["/pulls"][0]
	body := pull["body"].(string)
	for _, want := range []string{"replaces the data of testing-shop", "2026-01-02T03:04:05Z", "saves the current data first", "within a day", "`apps/shop`", "`apps/shop/restore-request.env` asks for the backup"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "stays as it is") || !strings.HasSuffix(pull["title"].(string), "and restore its data") {
		t.Errorf("title %q, body:\n%s", pull["title"], body)
	}
}

func TestOnlyTheDataOfAStackGoesBack(t *testing.T) {
	// The version from back then has no restore step, and is of no concern.
	h := newStackHub().withRestoreStep(false)
	g, merged := h.start(t)
	req := stackRequest()
	req.To, req.Backup = "", backup
	pr, err := g.RollBackStack(context.Background(), req)
	if err != nil || pr.Unmerged != "" || len(*merged) != 1 {
		t.Fatalf("%+v, %v, merged %v", pr, err, *merged)
	}
	if want := "clusterdeck/rollback-docker-testing-shop-head222-to-data"; pr.Branch != want {
		t.Errorf("branch = %s, want %s", pr.Branch, want)
	}
	if got := h.written(); len(got) != 1 || got["apps/shop/"+StackRequestFile] != "posted-blob-1" {
		t.Errorf("wrote %v, want only the request", got)
	}
	pull := h.posted["/pulls"][0]
	if body := pull["body"].(string); !strings.Contains(body, "replaces the data") || !strings.Contains(body, "version and settings stay") || !strings.Contains(body, "Requested by me@example.com") {
		t.Errorf("body:\n%s", body)
	}
	if pull["title"] != "Restore data of docker/testing-shop" {
		t.Errorf("title = %s", pull["title"])
	}
}

func TestAStackRollbackNeverBringsBackAnOldRequest(t *testing.T) {
	h := newStackHub().withRestoreStep(true)
	g, _ := h.start(t)
	if _, err := g.RollBackStack(context.Background(), stackRequest()); err != nil {
		t.Fatal(err)
	}
	got := h.written()
	if sha, wrote := got["apps/shop/"+StackRequestFile]; wrote || got["apps/shop/kustomization.yaml"] != "kust-v1" {
		t.Errorf("wrote %v with request %q, want the request left as it is", got, sha)
	}

	h = newStackHub().withRestoreStep(true)
	h.recursive["shopOld"] = slices.Clone(h.recursive["shopHead"])
	h.recursive["shopOld"][len(h.recursive["shopOld"])-1].SHA = sp("asked-old")
	g, _ = h.start(t)
	if _, err := g.RollBackStack(context.Background(), stackRequest()); !errors.Is(err, ErrNoChange) || len(h.posted) != 0 {
		t.Errorf("only the request differs: %v, wrote %v", err, h.posted)
	}
}

// updated makes the newest version of the hub's stack one of so long ago.
func (h *stackHub) updated(ago time.Duration) string {
	at := time.Now().Add(-ago).UTC().Truncate(time.Second).Format(time.RFC3339)
	h.history[0] = ghCommit(headCommit, "shop: 2.1.0", at)
	return at
}

func TestAStackGoesBackToTheDataFromBeforeTheUpdate(t *testing.T) {
	h := newStackHub().withRestoreStep(true)
	at := h.updated(24 * time.Hour)
	g, merged := h.start(t)
	req := stackRequest()
	req.Backup = BeforeUpdate
	pr, err := g.RollBackStack(context.Background(), req)
	if err != nil || pr.Unmerged != "" || len(*merged) != 1 {
		t.Fatalf("%+v, %v, merged %v", pr, err, *merged)
	}
	if got := h.blobs["posted-blob-1"]; !strings.Contains(got, "\nRESTORE_BEFORE_UPDATE="+at+"\nRESTORE_REQUESTED_AT=") || strings.Contains(got, "RESTORE_AFTER") {
		t.Errorf("request = %q, want the time of the version that replaced it", got)
	}
	if body := h.posted["/pulls"][0]["body"].(string); !strings.Contains(body, "from just before `head222` was deployed") || !strings.Contains(body, "Everything written after that is lost") {
		t.Errorf("body:\n%s", body)
	}
}

func TestDataFromBeforeAnUpdateThatIsRefused(t *testing.T) {
	const middle = "middle0aaaa"
	for name, tc := range map[string]struct {
		change func(*stackHub, *StackRequest)
		says   string
	}{
		"copies that old are gone": {func(h *stackHub, _ *StackRequest) { h.updated(29 * 24 * time.Hour) }, "no copy"},
		"without a version":        {func(_ *stackHub, r *StackRequest) { r.To = "" }, "no copy"},
		"the version that replaced it made no copy": {func(h *stackHub, _ *StackRequest) {
			h.history = slices.Insert(h.history, 1, any(ghCommit(middle, "shop: no step", time.Now().Add(-48*time.Hour).UTC().Format(time.RFC3339))))
			h.files[middle+":apps/shop/compose.yaml"] = "services: {}"
		}, "no copy"},
	} {
		h, req := newStackHub().withRestoreStep(true), stackRequest()
		h.updated(24 * time.Hour)
		req.Backup = BeforeUpdate
		tc.change(h, &req)
		g, merged := h.start(t)
		if _, err := g.RollBackStack(context.Background(), req); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.says) || len(h.posted) != 0 || len(*merged) != 0 {
			t.Errorf("%s: %v, wrote %v", name, err, h.posted)
		}
	}
}

func TestVersionsSayWhenTheirDataWasCopied(t *testing.T) {
	h := newStackHub().withRestoreStep(true)
	at := h.updated(27 * 24 * time.Hour)
	g, _ := h.start(t)
	list := func() []StackVersion {
		got, err := g.StackVersions(context.Background(), shopStacks(), "testing-shop", "")
		if err != nil || len(got) != 2 {
			t.Fatalf("%+v, %v", got, err)
		}
		return got
	}
	if got := list(); got[0].CopiedAt != nil || got[1].CopiedAt == nil || got[1].CopiedAt.UTC().Format(time.RFC3339) != at {
		t.Errorf("%+v, want the older one copied at %s", got, at)
	}
	h.updated(29 * 24 * time.Hour)
	if got := list(); got[1].CopiedAt != nil {
		t.Errorf("a copy that is gone: %+v", got[1])
	}
	h.updated(time.Hour)
	delete(h.files, headCommit+":apps/shop/"+StackRequestFile)
	if got := list(); got[1].CopiedAt != nil {
		t.Errorf("replaced by a version without a step: %+v", got[1])
	}
}

func TestDataRequestsThatAreRefused(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	for name, tc := range map[string]struct {
		change func(*stackHub, *StackRequest)
		want   error
		says   string
	}{
		"no restore step": {func(h *stackHub, _ *StackRequest) { *h = *newStackHub() }, ErrUnsupported, "nothing would restore"},
		"no restore step, only data": {func(h *stackHub, r *StackRequest) {
			*h = *newStackHub()
			r.To = ""
		}, ErrUnsupported, "nothing would restore"},
		"no restore step back then": {func(h *stackHub, _ *StackRequest) { *h = *newStackHub().withRestoreStep(false) }, ErrUnsupported, "without the data"},
		"neither version nor data":  {func(_ *stackHub, r *StackRequest) { r.To, r.Backup = "", "" }, ErrNoChange, "earlier"},
		"git changed, only data":    {func(_ *stackHub, r *StackRequest) { r.To, r.From = "", "older000" }, ErrInvalid, "newer change"},
		"no backup's time":          {func(_ *stackHub, r *StackRequest) { r.Backup = "latest" }, ErrInvalid, "not the time"},
		"more lines":                {func(_ *stackHub, r *StackRequest) { r.Backup = backup + "\nX=1" }, ErrInvalid, "not the time"},
		"another time zone":         {func(_ *stackHub, r *StackRequest) { r.Backup = "2026-01-02T03:04:05+01:00/2026-01-02T03:05:00+01:00" }, ErrInvalid, "not the time"},
		"it ends before it starts":  {func(_ *stackHub, r *StackRequest) { r.Backup = "2026-01-02T03:05:00Z/2026-01-02T03:04:05Z" }, ErrInvalid, "not the time"},
		"it takes no time":          {func(_ *stackHub, r *StackRequest) { r.Backup = "2026-01-02T03:05:00Z/2026-01-02T03:05:00Z" }, ErrInvalid, "not the time"},
		"it covers many backups":    {func(_ *stackHub, r *StackRequest) { r.Backup = "2026-01-02T03:04:05Z/2026-01-02T06:04:06Z" }, ErrInvalid, "not the time"},
		"it is still to come":       {func(_ *stackHub, r *StackRequest) { r.Backup = Backup(soon.Add(-time.Minute), soon) }, ErrInvalid, "not the time"},
	} {
		h, req := newStackHub().withRestoreStep(true), stackRequest()
		req.Backup = backup
		tc.change(h, &req)
		g, merged := h.start(t)
		if _, err := g.RollBackStack(context.Background(), req); !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.says) || len(h.posted) != 0 || len(*merged) != 0 {
			t.Errorf("%s: %v, wrote %v, want it refused about %q", name, err, h.posted, tc.says)
		}
	}
}

func TestADataRequestDoesNotJoinAnOpenPullRequest(t *testing.T) {
	for _, open := range []string{"old1111", "old1111-data", "data"} {
		h := newStackHub().withRestoreStep(true)
		h.open = []map[string]any{{"number": 5, "html_url": "https://github.com/o/r/pull/5", "head": map[string]any{"ref": "clusterdeck/rollback-docker-testing-shop-head222-to-" + open}}}
		g, _ := h.start(t)
		req := stackRequest()
		req.Backup = backup
		if _, err := g.RollBackStack(context.Background(), req); !errors.Is(err, ErrExists) || !strings.Contains(err.Error(), "pull/5") || len(h.posted) != 0 {
			t.Errorf("%s: %v, wrote %v", open, err, h.posted)
		}
	}
}

func TestAFailedRequestIsNotMerged(t *testing.T) {
	h := newStackHub().withRestoreStep(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/git/blobs") {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	req := stackRequest()
	req.Backup = backup
	if _, err := (&GitHub{API: srv.URL, Token: "t"}).RollBackStack(context.Background(), req); err == nil || Refused(err) || len(h.posted) != 0 {
		t.Errorf("%v, wrote %v", err, h.posted)
	}
}

func TestVersionsSayWhetherDataCanGoBackToo(t *testing.T) {
	h := newStackHub().withRestoreStep(false)
	g, _ := h.start(t)
	got, err := g.StackVersions(context.Background(), shopStacks(), "testing-shop", "")
	if err != nil || len(got) != 2 || !got[0].Restores || got[1].Restores {
		t.Fatalf("%+v, %v, want it for the newest only", got, err)
	}
	h.fail = "contents/apps/shop?ref=" + oldCommit
	if _, err := g.StackVersions(context.Background(), shopStacks(), "testing-shop", ""); err == nil {
		t.Error("GitHub failing must not look like a version without a restore step")
	}
}

func TestABackupIsNamedByWholeSecondsThatCoverIt(t *testing.T) {
	zone := time.FixedZone("", 3600)
	start := time.Date(2026, 1, 2, 4, 4, 5, 900, zone)
	for end, want := range map[time.Time]string{
		time.Date(2026, 1, 2, 4, 4, 59, 1, zone): backup,
		time.Date(2026, 1, 2, 4, 5, 0, 0, zone):  backup,
	} {
		if got := Backup(start, end); got != want {
			t.Errorf("%s to %s = %s, want %s", start, end, got, want)
		}
	}
}
