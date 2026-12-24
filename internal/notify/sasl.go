package notify

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // SCRAM-SHA-1 is what many XMPP servers offer
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"hash"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// scramMechanisms are the SCRAM logins supported, strongest first. PLAIN is
// used when a server offers none of them.
var scramMechanisms = []struct {
	name string
	hash func() hash.Hash
}{
	{"SCRAM-SHA-512", sha512.New},
	{"SCRAM-SHA-256", sha256.New},
	{"SCRAM-SHA-1", sha1.New},
}

// maxIterations bounds the work a server can ask for.
const maxIterations = 1_000_000

// saslConditions are the failure reasons of RFC 6120 section 6.5. Only these
// are repeated to the user, never other text from the server.
var saslConditions = []string{
	"aborted", "account-disabled", "credentials-expired", "encryption-required",
	"incorrect-encoding", "invalid-authzid", "invalid-mechanism", "malformed-request",
	"mechanism-too-weak", "not-authorized", "temporary-auth-failure",
}

var mechanismName = regexp.MustCompile(`^[A-Z0-9_-]{1,32}$`)

// saslReply is a challenge, success or failure element.
type saslReply struct {
	Text     string `xml:",chardata"`
	Children []struct {
		XMLName xml.Name
	} `xml:",any"`
}

// logIn authenticates with the best mechanism offered. Its errors never hold
// the password.
func (s *stream) logIn(offered []string, user, password string) error {
	has := map[string]bool{}
	var names []string
	for _, m := range offered {
		m = strings.ToUpper(strings.TrimSpace(m))
		if mechanismName.MatchString(m) {
			has[m] = true
			names = append(names, m)
		}
	}
	for _, m := range scramMechanisms {
		if has[m.name] {
			return s.logInSCRAM(m.name, newSCRAM(m.hash, user, password, rand.Text()))
		}
	}
	if !has["PLAIN"] {
		return fmt.Errorf("the server offers no login this app supports (it offers: %s)", strings.Join(names, ", "))
	}
	auth := []byte("\x00" + user + "\x00" + password)
	name, _, err := s.exchange(`auth`, ` mechanism='PLAIN'`, auth)
	if err == nil && name != "success" {
		err = errors.New("the server did not finish the login")
	}
	return refusal("PLAIN", err)
}

func (s *stream) logInSCRAM(mechanism string, c *scram) error {
	name, data, err := s.exchange(`auth`, ` mechanism='`+mechanism+`'`, []byte("n,,"+c.first()))
	if err != nil {
		return refusal(mechanism, err)
	}
	if name != "challenge" {
		return errors.New("the server sent no login challenge")
	}
	final, err := c.final(string(data))
	if err != nil {
		return err
	}
	if name, data, err = s.exchange(`response`, ``, []byte(final)); err != nil {
		return refusal(mechanism, err)
	}
	// The server proves it knows the password too, in the success element or
	// in one more challenge before it.
	if err := c.verify(string(data)); err != nil {
		return err
	}
	if name == "challenge" {
		if name, _, err = s.exchange(`response`, ``, nil); err != nil {
			return refusal(mechanism, err)
		}
	}
	if name != "success" {
		return errors.New("the server did not finish the login")
	}
	return nil
}

// saslFailure is the server's refusal, with its condition when known.
type saslFailure struct{ condition string }

func (f saslFailure) Error() string { return f.condition }

func refusal(mechanism string, err error) error {
	var f saslFailure
	if !errors.As(err, &f) {
		return err
	}
	msg := "the server refused the " + mechanism + " login"
	if f.condition != "" {
		msg += " (" + f.condition + ")"
	}
	return errors.New(msg)
}

// exchange sends one SASL element and reads the reply: a challenge or success
// with its decoded data, or a saslFailure.
func (s *stream) exchange(element, attrs string, data []byte) (string, []byte, error) {
	x := "<" + element + " xmlns='" + nsSASL + "'" + attrs + ">" + base64.StdEncoding.EncodeToString(data) + "</" + element + ">"
	if err := s.write(x); err != nil {
		return "", nil, err
	}
	se, err := s.next()
	if err != nil {
		return "", nil, err
	}
	var r saslReply
	if err := s.dec.DecodeElement(&r, &se); err != nil {
		return "", nil, err
	}
	switch se.Name.Local {
	case "challenge", "success":
		text := strings.TrimSpace(r.Text)
		if text == "=" { // empty data
			text = ""
		}
		out, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			return "", nil, errors.New("the server sent an unreadable login reply")
		}
		return se.Name.Local, out, nil
	}
	var f saslFailure
	for _, c := range r.Children {
		if slices.Contains(saslConditions, c.XMLName.Local) {
			f.condition = c.XMLName.Local
		}
	}
	return "", nil, f
}

// scram is the client side of one SCRAM login (RFC 5802), without channel
// binding.
type scram struct {
	hash       func() hash.Hash
	password   string
	nonce      string
	firstBare  string
	serverSign []byte
}

func newSCRAM(h func() hash.Hash, user, password, nonce string) *scram {
	user = strings.NewReplacer("=", "=3D", ",", "=2C").Replace(user)
	return &scram{hash: h, password: password, nonce: nonce, firstBare: "n=" + user + ",r=" + nonce}
}

func (c *scram) first() string { return c.firstBare }

func (c *scram) mac(key []byte, data string) []byte {
	m := hmac.New(c.hash, key)
	_, _ = m.Write([]byte(data))
	return m.Sum(nil)
}

// final answers the server's first message with the proof of the password.
func (c *scram) final(serverFirst string) (string, error) {
	bad := errors.New("the server sent a bad login challenge")
	attr := map[string]string{}
	for _, part := range strings.Split(serverFirst, ",") {
		k, v, _ := strings.Cut(part, "=")
		attr[k] = v
	}
	salt, err := base64.StdEncoding.DecodeString(attr["s"])
	if err != nil || len(salt) == 0 {
		return "", bad
	}
	iter, err := strconv.Atoi(attr["i"])
	if err != nil || iter < 1 || iter > maxIterations {
		return "", bad
	}
	if !strings.HasPrefix(attr["r"], c.nonce) || len(attr["r"]) == len(c.nonce) {
		return "", bad
	}
	salted, err := pbkdf2.Key(c.hash, c.password, salt, iter, c.hash().Size())
	if err != nil {
		return "", bad
	}
	clientKey := c.mac(salted, "Client Key")
	h := c.hash()
	_, _ = h.Write(clientKey)
	withoutProof := "c=biws,r=" + attr["r"]
	authMessage := c.firstBare + "," + serverFirst + "," + withoutProof
	proof := c.mac(h.Sum(nil), authMessage)
	subtle.XORBytes(proof, proof, clientKey)
	c.serverSign = c.mac(c.mac(salted, "Server Key"), authMessage)
	return withoutProof + ",p=" + base64.StdEncoding.EncodeToString(proof), nil
}

// verify checks the server's signature.
func (c *scram) verify(serverFinal string) error {
	v, _, _ := strings.Cut(strings.TrimPrefix(serverFinal, "v="), ",")
	sig, err := base64.StdEncoding.DecodeString(v)
	if !strings.HasPrefix(serverFinal, "v=") || err != nil || !hmac.Equal(sig, c.serverSign) {
		return errors.New("the server could not prove it knows the password")
	}
	return nil
}
