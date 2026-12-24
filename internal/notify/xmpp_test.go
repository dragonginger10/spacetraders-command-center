package notify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/tokens"
	"github.com/dragonginger10/spacetraders-command-center/internal/vault"
)

func TestParseXMPP(t *testing.T) {
	good := []struct {
		raw  string
		want XMPPConfig
	}{
		{"xmpps://alice:secret@chat.example.org/jp@chat.example.org",
			XMPPConfig{Secure: true, Host: "chat.example.org", Port: 5223, User: "alice", Password: "secret", To: "jp@chat.example.org"}},
		{"xmpp://alice:secret@chat.example.org:5333/jp@chat.example.org",
			XMPPConfig{Secure: false, Host: "chat.example.org", Port: 5333, User: "alice", Password: "secret", To: "jp@chat.example.org"}},
		{"xmpp://alice:p%40ss@chat.example.org/jp@other.example",
			XMPPConfig{Host: "chat.example.org", Port: 5222, User: "alice", Password: "p@ss", To: "jp@other.example"}},
	}
	for _, g := range good {
		got, err := ParseXMPP(g.raw)
		if err != nil {
			t.Errorf("%s: %v", g.raw, err)
			continue
		}
		if got != g.want {
			t.Errorf("%s: got %+v", g.raw, got)
		}
	}
	for _, raw := range []string{
		"http://alice:hunter2@chat.example.org/jp@chat.example.org",
		"xmpps://alice@chat.example.org/jp@chat.example.org",
		"xmpps://alice:hunter2@chat.example.org",
		"xmpps://alice:hunter2@chat.example.org/jp",
		"xmpps://alice:hunter2@chat.example.org/jp@a.org/kim@a.org",
		"xmpps://alice:hunter2@/jp@a.org",
		"xmpps://alice:hunter2@chat.example.org:notaport/jp@a.org",
		"",
	} {
		_, err := ParseXMPP(raw)
		if !errors.Is(err, ErrXMPPURL) {
			t.Errorf("%q: err %v", raw, err)
			continue
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: error leaks the password", raw)
		}
	}
	if ErrXMPPURL.Error() != "XMPP URL must look like xmpps://user:password@host/recipient@host." { //nolint:gosec // test copy, no real credential
		t.Errorf("copy %q", ErrXMPPURL.Error())
	}
}

func sendTo(t *testing.T, f *fakeXMPP, user, pass, body string) error {
	t.Helper()
	cfg, err := ParseXMPP(f.url(user, pass))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return SendXMPP(ctx, cfg, body, f.tlsConf())
}

func checkDelivered(t *testing.T, f *fakeXMPP, body string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		auths, binds, msgs := f.got()
		if len(msgs) == 1 {
			if len(auths) != 1 || auths[0] != "AGFsaWNlAHNlY3JldA==" {
				t.Errorf("auths %v", auths)
			}
			if len(binds) != 1 || binds[0] != "stcc" {
				t.Errorf("binds %v", binds)
			}
			if msgs[0] != (fakeMessage{To: "bob@127.0.0.1", Type: "chat", Body: body}) {
				t.Errorf("message %+v", msgs[0])
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no message arrived; got %v %v %v", auths, binds, msgs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSendXMPPDirectTLS(t *testing.T) {
	f := newFakeXMPP(t, true)
	if err := sendTo(t, f, "alice", "secret", "Hello."); err != nil {
		t.Fatal(err)
	}
	checkDelivered(t, f, "Hello.")
}

func TestSendXMPPStartTLS(t *testing.T) {
	f := newFakeXMPP(t, false)
	if err := sendTo(t, f, "alice", "secret", "Hello."); err != nil {
		t.Fatal(err)
	}
	checkDelivered(t, f, "Hello.")
}

func TestSendXMPPEscapesBody(t *testing.T) {
	f := newFakeXMPP(t, true)
	if err := sendTo(t, f, "alice", "secret", "<b>&'\""); err != nil {
		t.Fatal(err)
	}
	checkDelivered(t, f, "<b>&'\"")
}

func stageOf(t *testing.T, err error) string {
	t.Helper()
	var xe *XMPPError
	if !errors.As(err, &xe) {
		t.Fatalf("err %v is not an XMPPError", err)
	}
	return xe.Stage
}

func TestSendXMPPRefusesPlainText(t *testing.T) {
	f := newFakeXMPP(t, false)
	f.noTLS = true
	err := sendTo(t, f, "alice", "secret", "x")
	if got := stageOf(t, err); got != StageSecure {
		t.Fatalf("stage %q", got)
	}
	if auths, _, _ := f.got(); len(auths) != 0 {
		t.Fatalf("credentials sent without TLS: %v", auths)
	}
}

func TestSendXMPPNoPlain(t *testing.T) {
	f := newFakeXMPP(t, true)
	f.noPlain = true
	if got := stageOf(t, sendTo(t, f, "alice", "secret", "x")); got != StageLogIn {
		t.Fatalf("stage %q", got)
	}
}

func TestSendXMPPAuthFailure(t *testing.T) {
	f := newFakeXMPP(t, true)
	f.refuse = true
	if got := stageOf(t, sendTo(t, f, "alice", "secret", "x")); got != StageLogIn {
		t.Fatalf("stage %q", got)
	}
}

func TestSendXMPPUntrustedCert(t *testing.T) {
	f := newFakeXMPP(t, true)
	cfg, _ := ParseXMPP(f.url("alice", "secret"))
	err := SendXMPP(context.Background(), cfg, "x", nil) // system roots do not trust the test cert
	if got := stageOf(t, err); got != StageSecure {
		t.Fatalf("stage %q", got)
	}
}

func TestXMPPErrorsHideSecrets(t *testing.T) {
	const pass = "hunter2-very-secret"
	check := func(name string, err error, raw string) {
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		if strings.Contains(err.Error(), pass) || (raw != "" && strings.Contains(err.Error(), raw)) {
			t.Errorf("%s: %q leaks a secret", name, err.Error())
		}
	}
	refuse := newFakeXMPP(t, true)
	refuse.refuse = true
	check("log in", sendTo(t, refuse, "alice", pass, "x"), refuse.url("alice", pass))
	plain := newFakeXMPP(t, false)
	plain.noTLS = true
	check("secure", sendTo(t, plain, "alice", pass, "x"), plain.url("alice", pass))
	cfg, _ := ParseXMPP("xmpps://alice:" + pass + "@127.0.0.1:1/bob@127.0.0.1")
	check("connect", SendXMPP(context.Background(), cfg, "x", nil), "")
}

// newHerald returns a Herald over a fresh token store, with url stored when
// set, and the log it writes.
func newHerald(t *testing.T, url string) (*Herald, *bytes.Buffer) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	v, err := vault.LoadOrCreate(filepath.Join(t.TempDir(), "k"))
	if err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(st, v)
	if url != "" {
		if err := tk.Put(ctx, tokens.XMPP, secret.Secret(url)); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	h := NewHerald(tk, slog.New(slog.NewTextHandler(&buf, nil)))
	return h, &buf
}

func TestHeraldSendsEvents(t *testing.T) {
	f := newFakeXMPP(t, true)
	h, logs := newHerald(t, f.url("alice", "secret"))
	h.TLS = f.tlsConf()
	h.Notify(context.Background(), Event{Kind: KindShipBought, Message: "BADGER-3 joins the fleet."})
	h.Wait()
	checkDelivered(t, f, "BADGER-3 joins the fleet.")
	if !strings.Contains(logs.String(), "notable event") {
		t.Errorf("not logged: %s", logs)
	}
}

func TestHeraldWithoutURLOnlyLogs(t *testing.T) {
	h, logs := newHerald(t, "")
	h.Notify(context.Background(), Event{Kind: KindReset, Message: "A new age."})
	h.Wait()
	if !strings.Contains(logs.String(), "A new age.") {
		t.Errorf("not logged: %s", logs)
	}
	if err := h.Test(context.Background()); !errors.Is(err, ErrNoHerald) {
		t.Errorf("test without a URL: %v", err)
	}
}

func TestXMPPNotifyNeverBlocks(t *testing.T) {
	f := newFakeXMPP(t, true)
	f.silent = true
	h, logs := newHerald(t, f.url("alice", "secret"))
	h.TLS, h.Bound = f.tlsConf(), 200*time.Millisecond
	start := time.Now()
	h.Notify(context.Background(), Event{Kind: KindShipStuck, Message: "stuck"})
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("Notify took %s", d)
	}
	h.Wait()
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("the send was not bounded: %s", d)
	}
	out := logs.String()
	if !strings.Contains(out, "stage=secure") && !strings.Contains(out, "stage=connect") {
		t.Errorf("failure not logged with its stage: %s", out)
	}
	if strings.Contains(out, "secret@") || strings.Contains(out, "alice:secret") {
		t.Errorf("log leaks the URL: %s", out)
	}
}

func TestHeraldTest(t *testing.T) {
	f := newFakeXMPP(t, true)
	h, _ := newHerald(t, f.url("alice", "secret"))
	h.TLS = f.tlsConf()
	if err := h.Test(context.Background()); err != nil {
		t.Fatal(err)
	}
	checkDelivered(t, f, "Test from the command center.")

	f.refuse = true
	if got := stageOf(t, h.Test(context.Background())); got != StageLogIn {
		t.Fatalf("stage %q", got)
	}
}

func TestHeraldUnparsableURLOnlyLogs(t *testing.T) {
	h, logs := newHerald(t, "nonsense")
	h.Notify(context.Background(), Event{Kind: KindReset, Message: "x"})
	h.Wait()
	if !strings.Contains(logs.String(), "herald") {
		t.Errorf("an unusable URL is not reported: %s", logs)
	}
}

func TestSendXMPPSCRAM(t *testing.T) {
	f := newFakeXMPP(t, true)
	f.scram = true
	if err := sendTo(t, f, "alice", "secret", "x"); err != nil {
		t.Fatal(err)
	}
	err := sendTo(t, f, "alice", "wrong", "x")
	if err == nil || err.Error() != "xmpp log in: the server refused the SCRAM-SHA-256 login (not-authorized)" {
		t.Fatalf("err %v", err)
	}
}

func TestParseXMPPUserWithDomain(t *testing.T) {
	for raw, domain := range map[string]string{
		"xmpps://alice%40a.org:pw@a.org/jp@a.org":          "",
		"xmpps://alice@a.org:pw@a.org/jp@a.org":            "",
		"xmpps://alice%40chat.org:pw@vps.example/jp@a.org": "chat.org",
	} {
		c, err := ParseXMPP(raw)
		if err != nil || c.User != "alice" || c.Domain != domain {
			t.Errorf("%s: %+v %v", raw, c, err)
		}
	}
}
