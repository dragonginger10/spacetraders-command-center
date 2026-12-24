package notify

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/xml"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeXMPP is a tiny XMPP server for tests: it speaks just enough of the
// protocol for SendXMPP and records what it was sent.
type fakeXMPP struct {
	t        *testing.T
	ln       net.Listener
	cert     tls.Certificate
	direct   bool // TLS from the first byte (xmpps://)
	noTLS    bool // offer no STARTTLS
	noPlain  bool // offer only a login the app lacks
	scram    bool // offer SCRAM-SHA-256 beside PLAIN
	refuse   bool // fail the login
	silent   bool // accept and never answer
	pool     *x509.CertPool
	mu       sync.Mutex
	auths    []string // the base64 PLAIN payloads received
	binds    []string // resources bound
	messages []fakeMessage
}

type fakeMessage struct{ To, Type, Body string }

func newFakeXMPP(t *testing.T, direct bool) *fakeXMPP {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	f := &fakeXMPP{t: t, direct: direct, pool: pool,
		cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}}
	f.ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.ln.Close() })
	go f.serve()
	return f
}

func (f *fakeXMPP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeXMPP) tlsConf() *tls.Config {
	return &tls.Config{RootCAs: f.pool, MinVersion: tls.VersionTLS12}
}

// url is an XMPP URL for this server with recipient bob@127.0.0.1.
func (f *fakeXMPP) url(user, pass string) string {
	scheme := "xmpp"
	if f.direct {
		scheme = "xmpps"
	}
	return scheme + "://" + user + ":" + pass + "@127.0.0.1:" + strconv.Itoa(f.port()) + "/bob@127.0.0.1"
}

func (f *fakeXMPP) serve() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handle(c)
	}
}

const streamHead = `<?xml version='1.0'?><stream:stream xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams' from='127.0.0.1' id='s1' version='1.0'>`

func (f *fakeXMPP) handle(c net.Conn) {
	defer func() { _ = c.Close() }()
	if f.silent {
		_, _ = io.Copy(io.Discard, c)
		return
	}
	srvTLS := &tls.Config{Certificates: []tls.Certificate{f.cert}, MinVersion: tls.VersionTLS12}
	if f.direct {
		c = tls.Server(c, srvTLS)
	}
	secure := f.direct
	authed := false
	for {
		d := xml.NewDecoder(c)
		if _, err := nextStart(d); err != nil { // the stream header
			return
		}
		_, _ = io.WriteString(c, streamHead)
		switch {
		case !secure && !f.noTLS:
			_, _ = io.WriteString(c, `<stream:features><starttls xmlns='urn:ietf:params:xml:ns:xmpp-tls'><required/></starttls></stream:features>`)
		case !authed:
			mech := "<mechanism>PLAIN</mechanism>"
			if f.noPlain {
				mech = "<mechanism>X-OAUTH2</mechanism>"
			}
			if f.scram {
				mech += "<mechanism>SCRAM-SHA-256</mechanism>"
			}
			_, _ = io.WriteString(c, `<stream:features><mechanisms xmlns='urn:ietf:params:xml:ns:xmpp-sasl'>`+mech+`</mechanisms></stream:features>`)
		default:
			_, _ = io.WriteString(c, `<stream:features><bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'/></stream:features>`)
		}
		restart := false
		for !restart {
			se, err := nextStart(d)
			if err != nil {
				return
			}
			switch se.Name.Local {
			case "starttls":
				_ = d.Skip()
				_, _ = io.WriteString(c, `<proceed xmlns='urn:ietf:params:xml:ns:xmpp-tls'/>`)
				tc := tls.Server(c, srvTLS)
				if tc.Handshake() != nil {
					return
				}
				c, secure, restart = tc, true, true
			case "auth":
				var a struct {
					Text string `xml:",chardata"`
				}
				_ = d.DecodeElement(&a, &se)
				if f.scram {
					if !f.serveSCRAM(c, d, a.Text) {
						return
					}
					authed, restart = true, true
					continue
				}
				f.mu.Lock()
				f.auths = append(f.auths, a.Text)
				f.mu.Unlock()
				if f.refuse {
					_, _ = io.WriteString(c, `<failure xmlns='urn:ietf:params:xml:ns:xmpp-sasl'><not-authorized/></failure>`)
					return
				}
				_, _ = io.WriteString(c, `<success xmlns='urn:ietf:params:xml:ns:xmpp-sasl'/>`)
				authed, restart = true, true
			case "iq":
				var iq struct {
					ID   string `xml:"id,attr"`
					Bind struct {
						Resource string `xml:"resource"`
					} `xml:"bind"`
				}
				_ = d.DecodeElement(&iq, &se)
				f.mu.Lock()
				f.binds = append(f.binds, iq.Bind.Resource)
				f.mu.Unlock()
				_, _ = io.WriteString(c, `<iq type='result' id='`+iq.ID+`'><bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'><jid>alice@127.0.0.1/stcc</jid></bind></iq>`)
			case "message":
				var m struct {
					To   string `xml:"to,attr"`
					Type string `xml:"type,attr"`
					Body string `xml:"body"`
				}
				_ = d.DecodeElement(&m, &se)
				f.mu.Lock()
				f.messages = append(f.messages, fakeMessage(m))
				f.mu.Unlock()
			default:
				_ = d.Skip()
			}
		}
	}
}

func (f *fakeXMPP) got() (auths, binds []string, msgs []fakeMessage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...), append([]string(nil), f.binds...), append([]fakeMessage(nil), f.messages...)
}

// serveSCRAM runs a SCRAM-SHA-256 login for a user whose password is
// "secret", and reports whether the client's proof was right.
func (f *fakeXMPP) serveSCRAM(c net.Conn, d *xml.Decoder, auth string) bool {
	const sasl = ` xmlns='urn:ietf:params:xml:ns:xmpp-sasl'`
	b64 := base64.StdEncoding
	first, err := b64.DecodeString(auth)
	if err != nil {
		return false
	}
	bare := strings.TrimPrefix(string(first), "n,,")
	_, nonce, _ := strings.Cut(bare, ",r=")
	serverFirst := "r=" + nonce + "srv,s=" + b64.EncodeToString([]byte("salt")) + ",i=4096"
	_, _ = io.WriteString(c, `<challenge`+sasl+`>`+b64.EncodeToString([]byte(serverFirst))+`</challenge>`)
	se, err := nextStart(d)
	if err != nil {
		return false
	}
	var r struct {
		Text string `xml:",chardata"`
	}
	_ = d.DecodeElement(&r, &se)
	final, err := b64.DecodeString(r.Text)
	if err != nil {
		return false
	}
	withoutProof, proof, _ := strings.Cut(string(final), ",p=")
	mac := func(key []byte, data string) []byte {
		m := hmac.New(sha256.New, key)
		_, _ = m.Write([]byte(data))
		return m.Sum(nil)
	}
	salted, err := pbkdf2.Key(sha256.New, "secret", []byte("salt"), 4096, sha256.Size)
	if err != nil {
		return false
	}
	msg := bare + "," + serverFirst + "," + withoutProof
	clientKey := mac(salted, "Client Key")
	stored := sha256.Sum256(clientKey)
	want := mac(stored[:], msg)
	subtle.XORBytes(want, want, clientKey)
	if proof != b64.EncodeToString(want) {
		_, _ = io.WriteString(c, `<failure`+sasl+`><not-authorized/></failure>`)
		return false
	}
	v := "v=" + b64.EncodeToString(mac(mac(salted, "Server Key"), msg))
	_, _ = io.WriteString(c, `<success`+sasl+`>`+b64.EncodeToString([]byte(v))+`</success>`)
	return true
}
