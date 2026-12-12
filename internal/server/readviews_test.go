package server

import (
	"encoding/base64"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"amneziawg-controller/internal/contract"
)

// The named reads exist for pages, and this is the list of pages that show one.
// A read nobody asks for is a route nobody tests; a read naming a route that is
// not in the installation's allow list is a button that would always fail. This
// test is what keeps the three tables from drifting apart.
func TestEveryNamedReadIsAskedForByAPage(t *testing.T) {
	used := map[string]string{}
	for _, name := range installationReadsUsed {
		used[name] = "the installation's Advanced page"
	}
	for _, name := range serverReadsUsed {
		used[name] = "the server's Advanced page"
	}
	for _, name := range clientReadsUsed {
		used[name] = "a client row"
	}

	for _, view := range readViews {
		if _, ok := used[view.Name]; !ok {
			t.Errorf("read %q is defined but no page asks for it", view.Name)
		}
		if _, ok := contract.OpByName(view.Op); !ok {
			t.Errorf("read %q names operation %q, which is not in the allow list", view.Name, view.Op)
		}
	}
	for name, page := range used {
		if _, ok := readViewByName(name); !ok {
			t.Errorf("%s asks for read %q, which is not defined", page, name)
		}
	}
}

// TestAClientConfigIsShownAsAQRCode: the config card draws the peer's .conf as
// the image a phone scans, and says so instead when the config is past what the
// format carries. A QR of half a config is worse than a sentence.
func TestAClientConfigIsShownAsAQRCode(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, cid := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	before := commandIDs(st, rowID)
	postForm(t, client, "/installations/"+rowID+"/fetch", url.Values{
		"csrf": {csrf}, "view": {"client-config"}, "sid": {sid}, "cid": {cid},
		"back": {"/installations/" + rowID + "/servers/" + sid + "/clients"},
	})
	cmd := wantQueued(t, st, rowID, before, "GET", "/api/servers/"+sid+"/clients/"+cid+"/config")
	conf := "[Interface]\nPrivateKey = abc\nAddress = 10.0.0.2/24\n"
	st.ApplyResults(rowID, []contract.ControllerResult{{ID: cmd.ID, Status: 200, Body: base64Encode(conf)}})

	serverBase := "/installations/" + rowID + "/servers/" + sid
	page := pageOf(t, client, serverBase+"/clients")
	match := qrDataURI.FindStringSubmatch(page)
	if match == nil {
		t.Fatalf("the config card carries no QR image")
	}
	// The attribute is HTML-escaped by html/template (`+` arrives as &#43;),
	// which the browser decodes; the test has to as well before base64.
	image, err := base64.StdEncoding.DecodeString(html.UnescapeString(match[1]))
	if err != nil {
		t.Fatalf("the QR data is not base64: %v", err)
	}
	if len(image) < 8 || string(image[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Errorf("the QR data is not a PNG: % x", image[:8])
	}
	if !strings.Contains(page, "Scan with the AmneziaVPN app") {
		t.Error("the QR image carries no alt text")
	}

	// A config past the format's ceiling is not drawn: the card says so.
	big := strings.Repeat("# padding\n", 400) + conf
	before = commandIDs(st, rowID)
	postForm(t, client, "/installations/"+rowID+"/fetch", url.Values{
		"csrf": {csrf}, "view": {"client-config"}, "sid": {sid}, "cid": {cid},
		"back": {"/installations/" + rowID + "/servers/" + sid + "/clients"},
	})
	cmd = wantQueued(t, st, rowID, before, "GET", "/api/servers/"+sid+"/clients/"+cid+"/config")
	st.ApplyResults(rowID, []contract.ControllerResult{{ID: cmd.ID, Status: 200, Body: base64Encode(big)}})

	page = pageOf(t, client, serverBase+"/clients")
	if qrDataURI.MatchString(page) {
		t.Error("a config past the QR ceiling was still drawn as one")
	}
	if !strings.Contains(page, "This config is too large for a QR code") {
		t.Error("the card does not say why the QR is missing")
	}
}

// pageOf reads one page as a signed-in browser and returns its body.
func pageOf(t *testing.T, client *http.Client, path string) string {
	t.Helper()
	status, _, body := getBody(t, client, path)
	if status != http.StatusOK {
		t.Fatalf("GET %s = %d", path, status)
	}
	return body
}

// qrDataURI is the embedded image the config card draws, and its payload.
var qrDataURI = regexp.MustCompile(`data:image/png;base64,([^"]+)`)
