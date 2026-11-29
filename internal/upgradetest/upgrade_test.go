package upgradetest

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

// The made-up circle, its people and its city (the city of the e2e tests, in the Gulf of Guinea).
const (
	password     = "test password, made up" //nolint:gosec // G101: made up
	instanceName = "Test Upgrade Circle"
	citySlug     = "test-upgrade"
	cityName     = "Test Upgrade City"
)

var (
	cityBBox   = [4]float64{7.02, 0.31, 7.1, 0.37}
	cityCenter = [2]float64{7.06, 0.34}
)

// premigrateName is the name of a backup the server takes before applying migrations (migrations.BackupPrefix).
var premigrateName = regexp.MustCompile(`^premigrate_[0-9]{14}\.zip$`)

// TestUpgradeFromRelease (G6): a circle set up with the released binary OSFM_UPGRADE_FROM — the first maintainer
// through the setup wizard, its city, invites (one used by a member's registration, one kept, one revoked) and both
// people's sessions — is stopped, and the binary OSFM_UPGRADE_TO starts on the same data directory. It must back up
// the database and migrate it; the sessions, the people, the settings and the invites must be kept; both can sign in
// again with password and TOTP; the kept invite still registers a member; and the new features work on the migrated
// data. A second start of the new binary has nothing to migrate and takes no backup.
//
// Only the HTTP API is used, so the requests to the released binary are written out as that version expects them,
// not with the current Go types.
func TestUpgradeFromRelease(t *testing.T) {
	from, to := os.Getenv("OSFM_UPGRADE_FROM"), os.Getenv("OSFM_UPGRADE_TO")
	if from == "" || to == "" {
		t.Skip("set OSFM_UPGRADE_FROM (a released osfm binary) and OSFM_UPGRADE_TO (the current build) to run")
	}
	dir := filepath.Join(t.TempDir(), "data")
	addr := freeAddr(t)

	// --- The released version: an empty data directory, set up as a circle would be. ---
	old := startServer(t, from, dir, addr, "from")
	oldVersion := softwareVersion(t, old)
	code := setupCode(t, from, dir)

	keeper := &person{login: "test_keeper", name: "Test Keeper", c: old.client()}
	start := decode[enrolmentStart](t, keeper.c.post("/api/osfm/setup/password/start", map[string]any{
		"setupCode": code, "instanceName": instanceName, "loginName": keeper.login, "displayName": keeper.name,
		"password": password}).expect(t, http.StatusOK))
	keeper.secret = start.Secret
	keeperMe := decode[registered](t, keeper.c.post("/api/osfm/setup/password/confirm", map[string]any{
		"setupCode": code, "enrolment": start.Enrolment, "code": keeper.code(t)}).
		expect(t, http.StatusCreated)).Me
	if keeperMe.Role != "maintainer" {
		t.Fatalf("the first person is %+v, want a maintainer", keeperMe)
	}
	city := map[string]any{"slug": citySlug, "name": cityName, "bbox": cityBBox, "center": cityCenter}
	keeper.c.post("/api/osfm/setup/complete", map[string]any{"name": instanceName, "cities": []any{city}}).
		expect(t, http.StatusOK)

	usedInvite := createInvite(t, keeper.c)
	keptInvite := createInvite(t, keeper.c)
	revokedInvite := createInvite(t, keeper.c)
	keeper.c.post("/api/osfm/invites/"+revokedInvite.Invite.UUID+"/revoke", nil).expect(t, http.StatusOK)

	walker := &person{login: "test_walker", name: "Test Walker", c: old.client()}
	walkerMe := walker.register(t, usedInvite.Code)
	if walkerMe.Role != "member" {
		t.Fatalf("the invited person is %+v, want a member", walkerMe)
	}

	instanceBefore := decode[instance](t, keeper.c.get("/api/osfm/instance").expect(t, http.StatusOK))
	if instanceBefore.Name != instanceName || len(instanceBefore.Cities) != 1 {
		t.Fatalf("instance settings before the upgrade: %+v", instanceBefore)
	}
	statesBefore := inviteStates(t, keeper.c)
	wantStates := map[string]string{usedInvite.Invite.UUID: "used", keptInvite.Invite.UUID: "active",
		revokedInvite.Invite.UUID: "revoked"}
	if !equalMaps(statesBefore, wantStates) {
		t.Fatalf("invites before the upgrade: %v, want %v", statesBefore, wantStates)
	}
	backupsBefore := premigrateBackups(t, dir)
	old.stop(t)

	// --- The current version on the same data directory. ---
	cur := startServer(t, to, dir, addr, "to")
	newVersion := softwareVersion(t, cur)
	if newVersion == oldVersion {
		t.Fatalf("both binaries report version %q", newVersion)
	}
	t.Logf("upgraded from %s to %s", oldVersion, newVersion)

	// The database was backed up before the migrations: one new backup, a copy of pb_data with the database.
	backups := premigrateBackups(t, dir)
	if len(backups) != len(backupsBefore)+1 {
		t.Fatalf("backups before migrations: %v before the upgrade, %v after; want one more", backupsBefore, backups)
	}
	checkBackupHasDatabase(t, filepath.Join(dir, "pb_data", "backups", backups[len(backups)-1]))

	// The sessions of the released version still work, for the same people.
	for _, p := range []struct {
		who  *person
		want me
	}{{keeper, keeperMe}, {walker, walkerMe}} {
		p.who.c.base = cur.base
		got := decode[me](t, p.who.c.get("/api/osfm/me").expect(t, http.StatusOK))
		if got != p.want {
			t.Errorf("%s's session after the upgrade: %+v, want %+v", p.who.login, got, p.want)
		}
	}

	// Both sign in again on new clients, with password and TOTP.
	for _, p := range []struct {
		who  *person
		want me
	}{{keeper, keeperMe}, {walker, walkerMe}} {
		p.who.c = cur.client()
		got := p.who.signIn(t)
		if got != p.want {
			t.Errorf("%s signed in as %+v, want %+v", p.who.login, got, p.want)
		}
	}

	// The settings are kept; the settings added since have their defaults.
	after := decode[instance](t, keeper.c.get("/api/osfm/instance").expect(t, http.StatusOK))
	if after.Name != instanceBefore.Name || !slices.EqualFunc(after.Cities, instanceBefore.Cities, cityEqual) {
		t.Errorf("instance settings after the upgrade: %+v, before: %+v", after, instanceBefore)
	}
	maintainerView := decode[map[string]any](t, keeper.c.get("/api/osfm/instance").expect(t, http.StatusOK))
	for _, key := range []string{"reportThreshold", "inviteCooldownDays", "geocoderEnabled"} {
		if _, ok := maintainerView[key]; !ok {
			t.Errorf("the maintainer's settings after the upgrade lack %q: %v", key, maintainerView)
		}
	}

	// The invites are kept with their states, and the kept one still registers a member.
	if got := inviteStates(t, keeper.c); !equalMaps(got, wantStates) {
		t.Errorf("invites after the upgrade: %v, want %v", got, wantStates)
	}
	valid := decode[struct {
		Valid bool `json:"valid"`
	}](t, cur.client().post("/api/osfm/invites/check", map[string]any{"code": keptInvite.Code}).
		expect(t, http.StatusOK))
	if !valid.Valid {
		t.Errorf("the kept invite is not valid after the upgrade")
	}
	newcomer := &person{login: "test_newcomer", name: "Test Newcomer", c: cur.client()}
	if got := newcomer.register(t, keptInvite.Code); got.Role != "member" {
		t.Errorf("registered with the kept invite: %+v", got)
	}
	wantStates[keptInvite.Invite.UUID] = "used"
	if got := inviteStates(t, keeper.c); !equalMaps(got, wantStates) {
		t.Errorf("invites after the newcomer's registration: %v, want %v", got, wantStates)
	}

	// The features of the current version work on the migrated data: the member from the released version records a
	// place with a recommendation, and the maintainer sees the backup the upgrade took.
	created := decode[struct {
		Place          string `json:"place"`
		Recommendation string `json:"recommendation"`
	}](t, walker.c.post("/api/osfm/places", map[string]any{
		"name": "Test Upgrade Noodles", "lat": 0.34, "lon": 7.06,
		"recommendation": map[string]any{"attitude": "good", "text": "Test text after the upgrade"},
	}).expect(t, http.StatusCreated))
	card := decode[struct {
		City            string `json:"city"`
		Recommendations []struct {
			UUID        string `json:"uuid"`
			DisplayName string `json:"displayName"`
			IsMine      bool   `json:"isMine"`
		} `json:"recommendations"`
	}](t, keeper.c.get("/api/osfm/places/"+created.Place).expect(t, http.StatusOK))
	if card.City != citySlug || len(card.Recommendations) != 1 ||
		card.Recommendations[0].UUID != created.Recommendation ||
		card.Recommendations[0].DisplayName != walker.name || card.Recommendations[0].IsMine {
		t.Errorf("the place card for the maintainer: %+v", card)
	}
	listed := decode[struct {
		Backups []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"backups"`
	}](t, keeper.c.get("/api/osfm/backups").expect(t, http.StatusOK))
	if !slices.ContainsFunc(listed.Backups, func(b struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}) bool {
		return b.Name == backups[len(backups)-1] && b.Kind == "premigrate"
	}) {
		t.Errorf("the backup before migrations is not listed: %+v", listed)
	}
	cur.stop(t)

	// A second start has nothing to migrate: no further backup, and the data is still there.
	again := startServer(t, to, dir, addr, "to-again")
	if got := premigrateBackups(t, dir); !slices.Equal(got, backups) {
		t.Errorf("backups before migrations after a second start: %v, want %v", got, backups)
	}
	walker.c.base = again.base
	if got := decode[me](t, walker.c.get("/api/osfm/me").expect(t, http.StatusOK)); got != walkerMe {
		t.Errorf("after a second start: %+v, want %+v", got, walkerMe)
	}
	again.stop(t)
}

// --- People ---

type me struct {
	UUID        string `json:"uuid"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

type enrolmentStart struct {
	Enrolment string `json:"enrolment"`
	Secret    string `json:"secret"`
}

type registered struct {
	Me            me       `json:"me"`
	RecoveryCodes []string `json:"recoveryCodes"`
}

// person is someone who registered with password and TOTP, and the browser they use.
type person struct {
	login, name string
	secret      string // the TOTP secret, base32
	lastStep    int64  // the last TOTP time step used; the server takes each step once
	c           *client
}

// register registers the person with an invite code, password and TOTP; they are signed in afterwards.
func (p *person) register(t *testing.T, invite string) me {
	t.Helper()
	start := decode[enrolmentStart](t, p.c.post("/api/osfm/register/password/start", map[string]any{
		"invite": invite, "loginName": p.login, "displayName": p.name, "password": password}).
		expect(t, http.StatusOK))
	p.secret = start.Secret
	return decode[registered](t, p.c.post("/api/osfm/register/password/confirm", map[string]any{
		"invite": invite, "enrolment": start.Enrolment, "code": p.code(t)}).expect(t, http.StatusCreated)).Me
}

// signIn signs the person in with password and a TOTP code.
func (p *person) signIn(t *testing.T) me {
	t.Helper()
	ticket := decode[struct {
		Ticket string `json:"ticket"`
	}](t, p.c.post("/api/osfm/signin/password", map[string]any{"loginName": p.login, "password": password}).
		expect(t, http.StatusOK))
	signedIn := decode[struct {
		Me me `json:"me"`
	}](t, p.c.post("/api/osfm/signin/totp", map[string]any{"ticket": ticket.Ticket, "code": p.code(t)}).
		expect(t, http.StatusOK))
	if p.c.session == "" {
		t.Fatalf("%s: no session cookie after signing in", p.login)
	}
	return signedIn.Me
}

// code returns a TOTP code of a time step later than the last one used, within the one step of clock skew the
// server allows; it waits when those are used up.
func (p *person) code(t *testing.T) string {
	t.Helper()
	const period = 30
	if p.lastStep == 0 {
		p.lastStep = -1
	}
	for {
		current := time.Now().Unix() / period
		step := max(current, p.lastStep+1)
		if step <= current+1 {
			p.lastStep = step
			code, err := totp.GenerateCode(p.secret, time.Unix(step*period, 0))
			if err != nil {
				t.Fatal(err)
			}
			return code
		}
		time.Sleep(time.Until(time.Unix((step-1)*period, 0)) + 50*time.Millisecond)
	}
}

// --- Settings and invites ---

type city struct {
	Slug   string     `json:"slug"`
	Name   string     `json:"name"`
	BBox   [4]float64 `json:"bbox"`
	Center [2]float64 `json:"center"`
}

func cityEqual(a, b city) bool { return a == b }

type instance struct {
	Name   string `json:"name"`
	Cities []city `json:"cities"`
}

type createdInvite struct {
	Invite struct {
		UUID  string `json:"uuid"`
		State string `json:"state"`
	} `json:"invite"`
	Code string `json:"code"`
}

func createInvite(t *testing.T, c *client) createdInvite {
	t.Helper()
	return decode[createdInvite](t, c.post("/api/osfm/invites", map[string]any{"days": 7}).
		expect(t, http.StatusCreated))
}

// inviteStates returns the state of every invite the maintainer's client lists, by uuid.
func inviteStates(t *testing.T, c *client) map[string]string {
	t.Helper()
	list := decode[struct {
		Invites []struct {
			UUID  string `json:"uuid"`
			State string `json:"state"`
		} `json:"invites"`
	}](t, c.get("/api/osfm/invites").expect(t, http.StatusOK))
	states := map[string]string{}
	for _, i := range list.Invites {
		states[i.UUID] = i.State
	}
	return states
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// --- Backups ---

// premigrateBackups returns the names of the backups taken before migrations, oldest first.
func premigrateBackups(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, "pb_data", "backups"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if premigrateName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names
}

func checkBackupHasDatabase(t *testing.T, path string) {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	for _, f := range zr.File {
		if f.Name == "data.db" && f.UncompressedSize64 > 0 {
			return
		}
	}
	t.Errorf("%s has no data.db", filepath.Base(path))
}

// --- Servers ---

type server struct {
	base string
	cmd  *exec.Cmd
	log  string
	done chan struct{}
}

// freeAddr returns a local address with a port that is free now; both versions listen on it, so that the browsers'
// cookies of the released version go to the current one.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// serverEnv is the caller's environment without any OSFM setting, plus the data directory and, when addr is not
// empty, the listen address: the instance is configured as an operator would, with the environment (`--dir` is
// PocketBase's own flag, for pb_data only).
func serverEnv(dir, addr string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "OSFM_") {
			env = append(env, kv)
		}
	}
	env = append(env, "OSFM_DATA_DIR="+dir)
	if addr != "" {
		env = append(env, "OSFM_LISTEN="+addr)
	}
	return env
}

// startServer runs `bin serve` on the data directory and waits for its health check. The server's output goes to a
// log file next to the data directory, printed when the test fails; the server is stopped when the test ends.
func startServer(t *testing.T, bin, dir, addr, name string) *server {
	t.Helper()
	logPath := filepath.Join(filepath.Dir(dir), "osfm-"+name+".log")
	logFile, err := os.Create(logPath) //nolint:gosec // G304: the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "serve") //nolint:gosec // G204, G702: the binaries under test
	cmd.Env = serverEnv(dir, addr)
	cmd.Dir = filepath.Dir(dir)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &server{base: "http://" + addr, cmd: cmd, log: logPath, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		close(s.done)
	}()
	t.Cleanup(func() {
		s.stop(t)
		if t.Failed() {
			if b, err := os.ReadFile(logPath); err == nil { //nolint:gosec // G304: as above
				t.Logf("log of %s:\n%s", name, b)
			}
		}
	})
	health := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(60 * time.Second)
	for {
		select {
		case <-s.done:
			t.Fatalf("%s exited before answering its health check", name)
		default:
		}
		resp, err := health.Get(s.base + "/api/health") //nolint:gosec // G107, G704: the local server
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return s
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not answer its health check", name)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// stop stops the server with SIGTERM, as a service manager does, and kills it if it has not exited after 20 s.
func (s *server) stop(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
		return
	default:
	}
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(20 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.done
		t.Errorf("%s did not stop on SIGTERM", s.cmd.Path)
	}
}

func (s *server) client() *client {
	return &client{base: s.base, httpClient: http.Client{Timeout: 30 * time.Second}}
}

func setupCode(t *testing.T, bin, dir string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "setup-code") //nolint:gosec // G204, G702: the binary under test
	cmd.Env = serverEnv(dir, "")
	cmd.Dir = filepath.Dir(dir)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("setup-code: %v", err)
	}
	code := strings.TrimSpace(string(out))
	if code == "" {
		t.Fatal("setup-code printed nothing")
	}
	return code
}

func softwareVersion(t *testing.T, s *server) string {
	t.Helper()
	v := decode[struct {
		SoftwareVersion string `json:"softwareVersion"`
	}](t, s.client().get("/.well-known/osfm.json").expect(t, http.StatusOK)).SoftwareVersion
	if v == "" {
		t.Fatal("no softwareVersion in /.well-known/osfm.json")
	}
	return v
}

// --- HTTP ---

// client is one browser: it keeps the session cookie the server sets (whatever its name: with or without the
// __Host- prefix) and sends the X-OSFM header on writes, as the web app does.
type client struct {
	base       string
	cookie     string // the session cookie's name
	session    string // its value, "" without a session
	httpClient http.Client
}

type response struct {
	method, path string
	status       int
	body         []byte
}

func (c *client) get(path string) *response { return c.do(http.MethodGet, path, nil) }

func (c *client) post(path string, body any) *response { return c.do(http.MethodPost, path, body) }

func (c *client) do(method, path string, body any) *response {
	var reader io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, reader) //nolint:gosec // G704: the local server under test
	if err != nil {
		panic(err)
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-OSFM", "1")
	}
	if c.session != "" {
		req.AddCookie(&http.Cookie{Name: c.cookie, Value: c.session}) //nolint:gosec // G124: a request cookie
	}
	resp, err := c.httpClient.Do(req) //nolint:gosec // G704: the local server under test
	if err != nil {
		return &response{method: method, path: path, status: 0, body: []byte(err.Error())}
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	for _, ck := range resp.Cookies() {
		if strings.HasSuffix(ck.Name, "osfm_session") {
			c.cookie = ck.Name
			if ck.Value == "" || ck.MaxAge < 0 {
				c.session = ""
			} else {
				c.session = ck.Value
			}
		}
	}
	return &response{method: method, path: path, status: resp.StatusCode, body: b}
}

func (r *response) expect(t *testing.T, status int) *response {
	t.Helper()
	if r.status != status {
		t.Fatalf("%s %s: status %d, want %d: %s", r.method, r.path, r.status, status, strings.TrimSpace(string(r.body)))
	}
	return r
}

func decode[T any](t *testing.T, r *response) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(r.body, &v); err != nil {
		t.Fatalf("%s %s: decode %T: %v: %s", r.method, r.path, v, err, r.body)
	}
	return v
}
