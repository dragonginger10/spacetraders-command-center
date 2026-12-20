package notify

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
)

// ErrXMPPURL is the error of every XMPP URL that cannot be used. Its text
// is shown to the user and never holds the URL.
var ErrXMPPURL = errors.New("XMPP URL must look like xmpps://user:password@host/recipient@host.") //nolint:staticcheck // user-facing copy, a full sentence

// XMPP connection stages, named in an XMPPError.
const (
	StageConnect = "connect"
	StageSecure  = "secure"
	StageLogIn   = "log in"
	StageSend    = "send"
)

// XMPPConfig is a parsed XMPP URL, in the Apprise form:
// xmpp[s]://user:password@host[:port]/recipient-jid. xmpps uses TLS from
// the first byte (default port 5223); xmpp requires STARTTLS (port 5222).
type XMPPConfig struct {
	Secure   bool
	Host     string
	Port     int
	User     string
	Password secret.Secret
	To       string
}

// ParseXMPP reads an XMPP URL. Every failure is ErrXMPPURL.
func ParseXMPP(raw string) (XMPPConfig, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return XMPPConfig{}, ErrXMPPURL
	}
	var c XMPPConfig
	switch u.Scheme {
	case "xmpps":
		c.Secure, c.Port = true, 5223
	case "xmpp":
		c.Port = 5222
	default:
		return XMPPConfig{}, ErrXMPPURL
	}
	if u.User == nil {
		return XMPPConfig{}, ErrXMPPURL
	}
	pass, ok := u.User.Password()
	c.User, c.Password, c.Host = u.User.Username(), secret.Secret(pass), u.Hostname()
	if !ok || c.User == "" || pass == "" || c.Host == "" {
		return XMPPConfig{}, ErrXMPPURL
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return XMPPConfig{}, ErrXMPPURL
		}
		c.Port = n
	}
	to := strings.TrimPrefix(u.Path, "/")
	if to == "" || strings.Contains(to, "/") || !strings.Contains(to, "@") || u.RawQuery != "" || u.Fragment != "" {
		return XMPPConfig{}, ErrXMPPURL
	}
	c.To = to
	return c, nil
}

// XMPPError is a failed send at one Stage. Its text names the stage and the
// cause, never the password or the URL.
type XMPPError struct {
	Stage string
	Err   error
}

func (e *XMPPError) Error() string { return "xmpp " + e.Stage + ": " + e.Err.Error() }

func (e *XMPPError) Unwrap() error { return e.Err }

func stageErr(stage string, err error) error { return &XMPPError{Stage: stage, Err: err} }

const (
	nsStream = "http://etherx.jabber.org/streams"
	nsTLS    = "urn:ietf:params:xml:ns:xmpp-tls"
	nsSASL   = "urn:ietf:params:xml:ns:xmpp-sasl"
	nsBind   = "urn:ietf:params:xml:ns:xmpp-bind"
)

// features is a stream:features element.
type features struct {
	StartTLS   *struct{} `xml:"starttls"`
	Mechanisms []string  `xml:"mechanisms>mechanism"`
	Bind       *struct{} `xml:"bind"`
}

// SendXMPP opens one connection, logs in with SASL PLAIN over TLS, sends
// body as a chat message to cfg.To and closes. tlsConf may be nil; its
// RootCAs, when set, are trusted instead of the system's. ctx bounds the
// whole exchange.
func SendXMPP(ctx context.Context, cfg XMPPConfig, body string, tlsConf *tls.Config) error {
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	var d net.Dialer
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return stageErr(StageConnect, errors.New("cannot reach the server"))
	}
	conn := raw
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()

	tc := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	if tlsConf != nil && tlsConf.RootCAs != nil {
		tc.RootCAs = tlsConf.RootCAs
	}
	secure := func() error {
		t := tls.Client(conn, tc)
		if err := t.HandshakeContext(ctx); err != nil {
			return stageErr(StageSecure, fmt.Errorf("TLS: %w", err))
		}
		conn = t
		return nil
	}
	if cfg.Secure {
		if err := secure(); err != nil {
			return err
		}
	}
	s := &stream{conn: func() io.ReadWriter { return conn }, host: cfg.Host}

	f, err := s.open()
	if err != nil {
		return stageErr(StageConnect, err)
	}
	if !cfg.Secure {
		if f.StartTLS == nil {
			return stageErr(StageSecure, errors.New("the server offers no STARTTLS"))
		}
		if err := s.write(`<starttls xmlns='` + nsTLS + `'/>`); err != nil {
			return stageErr(StageSecure, err)
		}
		if se, err := s.next(); err != nil || se.Name.Local != "proceed" {
			return stageErr(StageSecure, errors.New("the server refused STARTTLS"))
		}
		if err := secure(); err != nil {
			return err
		}
		if f, err = s.open(); err != nil {
			return stageErr(StageSecure, err)
		}
	}

	plain := false
	for _, m := range f.Mechanisms {
		plain = plain || strings.EqualFold(strings.TrimSpace(m), "PLAIN")
	}
	if !plain {
		return stageErr(StageLogIn, errors.New("the server offers no PLAIN login"))
	}
	auth := base64.StdEncoding.EncodeToString([]byte("\x00" + cfg.User + "\x00" + cfg.Password.Reveal()))
	if err := s.write(`<auth xmlns='` + nsSASL + `' mechanism='PLAIN'>` + auth + `</auth>`); err != nil {
		return stageErr(StageLogIn, err)
	}
	se, err := s.next()
	if err != nil {
		return stageErr(StageLogIn, err)
	}
	if se.Name.Local != "success" {
		return stageErr(StageLogIn, errors.New("the server refused the login"))
	}
	if _, err := s.open(); err != nil {
		return stageErr(StageLogIn, err)
	}

	if err := s.write(`<iq type='set' id='bind1'><bind xmlns='` + nsBind + `'><resource>stcc</resource></bind></iq>`); err != nil {
		return stageErr(StageSend, err)
	}
	se, err = s.next()
	if err != nil {
		return stageErr(StageSend, err)
	}
	var iq struct {
		Type string `xml:"type,attr"`
	}
	if err := s.dec.DecodeElement(&iq, &se); err != nil || se.Name.Local != "iq" || iq.Type != "result" {
		return stageErr(StageSend, errors.New("the server refused the resource"))
	}

	var msg strings.Builder
	msg.WriteString(`<message type='chat' to='`)
	if err := xml.EscapeText(&msg, []byte(cfg.To)); err != nil {
		return stageErr(StageSend, err)
	}
	msg.WriteString(`'><body>`)
	if err := xml.EscapeText(&msg, []byte(body)); err != nil {
		return stageErr(StageSend, err)
	}
	msg.WriteString(`</body></message></stream:stream>`)
	if err := s.write(msg.String()); err != nil {
		return stageErr(StageSend, err)
	}
	// Wait for the server to close its side, so the message is handled
	// before the connection drops; a read error here is not a failure.
	_, _ = io.Copy(io.Discard, conn)
	return nil
}

// stream reads and writes one XMPP stream over the current connection.
type stream struct {
	conn func() io.ReadWriter
	host string
	dec  *xml.Decoder
}

func (s *stream) write(x string) error {
	_, err := io.WriteString(s.conn(), x)
	return err
}

// open starts a new stream (after connecting, STARTTLS or login) and
// returns the server's features.
func (s *stream) open() (features, error) {
	var f features
	var host strings.Builder
	_ = xml.EscapeText(&host, []byte(s.host))
	head := `<?xml version='1.0'?><stream:stream to='` + host.String() + `' version='1.0' xmlns='jabber:client' xmlns:stream='` + nsStream + `'>`
	if err := s.write(head); err != nil {
		return f, err
	}
	s.dec = xml.NewDecoder(s.conn())
	se, err := s.next()
	if err != nil {
		return f, err
	}
	if se.Name.Local != "stream" {
		return f, errors.New("no stream from the server")
	}
	if se, err = s.next(); err != nil {
		return f, err
	}
	if se.Name.Local != "features" {
		return f, errors.New("no features from the server")
	}
	if err := s.dec.DecodeElement(&f, &se); err != nil {
		return f, fmt.Errorf("read features: %w", err)
	}
	return f, nil
}

// next returns the next start element.
func (s *stream) next() (xml.StartElement, error) { return nextStart(s.dec) }

func nextStart(d *xml.Decoder) (xml.StartElement, error) {
	for {
		tok, err := d.Token()
		if err != nil {
			return xml.StartElement{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, nil
		case xml.EndElement:
			if t.Name.Local == "stream" {
				return xml.StartElement{}, io.EOF
			}
		}
	}
}
