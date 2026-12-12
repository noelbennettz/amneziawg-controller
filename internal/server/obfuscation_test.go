package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

// createPayload decodes the body of the newest command of a row: what the panel
// actually queued, which is the thing a form is judged by.
func createPayload(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("the queued body is not JSON: %v (%s)", err, raw)
	}
	return payload
}

// TestTheCreateFormCarriesTheDnsAndObfuscationChoices: both of these are the
// installation's own create payload, and the panel's form is a way to fill it in.
// A choice that never reaches the body is a switch that lies.
func TestTheCreateFormCarriesTheDnsAndObfuscationChoices(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, _, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	full := url.Values{
		"csrf": {csrf},
		"name": {"hk-02"},
		// DNS: the list, not the server's own forwarder.
		"dns_via_server": {"false"},
		"dns":            {"1.1.1.1, 9.9.9.9"},
		// A complete custom obfuscation set, beside the switch that makes it
		// mean anything.
		"obfuscation": {"true"},
		"jc":          {"3"}, "jmin": {"10"}, "jmax": {"50"},
		"s1": {"45"}, "s2": {"58"}, "s3": {"47"}, "s4": {"48"},
		"h1": {"1001"}, "h2": {"1002"}, "h3": {"1003"}, "h4": {"1004"},
		"random_trailers":          {"1"},
		"disable_cookies":          {"1"},
		"content_padding_addition": {"5-10"},
	}
	status, location := postedTo(t, client, "/installations/"+rowID+"/servers", full)
	if status != http.StatusSeeOther || location != "/installations/"+rowID+"/instance" {
		t.Fatalf("POST the create form = %d to %q, want 303 to the instance page", status, location)
	}

	commands := st.Commands(rowID)
	if len(commands) != 1 {
		t.Fatalf("%d commands queued, want 1", len(commands))
	}
	body, err := base64Decode(commands[0].Body)
	if err != nil {
		t.Fatalf("the queued body is not base64: %v", err)
	}
	payload := createPayload(t, body)

	if got, want := payload["dns_via_server"], false; got != want {
		t.Errorf("dns_via_server = %v, want %v", got, want)
	}
	if dns, ok := payload["dns"].([]any); !ok || len(dns) != 2 || dns[0] != "1.1.1.1" {
		t.Errorf("dns = %v, want the two addresses the form listed", payload["dns"])
	}
	if got, want := payload["obfuscation"], true; got != want {
		t.Errorf("obfuscation = %v, want true: a parameter set only takes effect while it is on", got)
	}
	params, ok := payload["obfuscation_params"].(map[string]any)
	if !ok {
		t.Fatalf("the body carries no obfuscation_params: %v", payload)
	}
	for key, want := range map[string]float64{
		"Jc": 3, "Jmin": 10, "Jmax": 50,
		"S1": 45, "S2": 58, "S3": 47, "S4": 48,
		"H1": 1001, "H2": 1002, "H3": 1003, "H4": 1004,
	} {
		if got, _ := params[key].(float64); got != want {
			t.Errorf("%s = %v, want %v", key, params[key], want)
		}
	}
	for _, key := range []string{"RandomTrailers", "DisableCookies"} {
		if got, want := params[key], true; got != want {
			t.Errorf("%s = %v, want %v (the box was ticked)", key, got, want)
		}
	}
	if got := params["ContentPaddingAddition"]; got != "5-10" {
		t.Errorf("ContentPaddingAddition = %v, want the range the form carried", got)
	}
}

// TestAnIncompleteObfuscationSetIsRefusedHere: the installation would answer with
// a sentence about a number nobody typed, one beat later. The panel knows which
// field is empty, so it says so before anything is queued.
func TestAnIncompleteObfuscationSetIsRefusedHere(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, _, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	status, _ := postedTo(t, client, "/installations/"+rowID+"/servers", url.Values{
		"csrf": {csrf}, "name": {"half"}, "obfuscation": {"true"}, "s1": {"45"},
	})
	if status != http.StatusBadRequest {
		t.Errorf("a half-filled obfuscation block beside an explicit \"on\" = %d, want 400", status)
	}
	if queue := st.Commands(rowID); len(queue) != 0 {
		t.Errorf("%d commands were queued from a refused form; nothing should have been", len(queue))
	}

	// With the switch off (or left at the installation's default) the block is
	// not shown, so a leftover value is not a half-filled set and not an error:
	// it is dropped, and the box keeps its own default.
	before := commandIDs(st, rowID)
	status, _ = postedTo(t, client, "/installations/"+rowID+"/servers", url.Values{
		"csrf": {csrf}, "name": {"off"}, "obfuscation": {"false"}, "s1": {"45"},
	})
	if status != http.StatusSeeOther {
		t.Fatalf("a left-over obfuscation number beside \"off\" = %d, want 303", status)
	}
	cmd := wantQueued(t, st, rowID, before, "POST", "/api/servers")
	body, err := base64Decode(cmd.Body)
	if err != nil {
		t.Fatalf("the queued body is not base64: %v", err)
	}
	payload := createPayload(t, body)
	if _, ok := payload["obfuscation_params"]; ok {
		t.Errorf("a set the form never showed travelled anyway: %v", payload)
	}
	if got, want := payload["obfuscation"], false; got != want {
		t.Errorf("obfuscation = %v, want %v", got, want)
	}

	// And an empty block is not a half-filled one: it means "the box generates
	// the set", which is what an ordinary create does.
	before = commandIDs(st, rowID)
	status, _ = postedTo(t, client, "/installations/"+rowID+"/servers", url.Values{
		"csrf": {csrf}, "name": {"generated"}, "dns_via_server": {"true"},
	})
	if status != http.StatusSeeOther {
		t.Fatalf("a create with no custom set = %d, want 303", status)
	}
	cmd = wantQueued(t, st, rowID, before, "POST", "/api/servers")
	body, err = base64Decode(cmd.Body)
	if err != nil {
		t.Fatalf("the queued body is not base64: %v", err)
	}
	payload = createPayload(t, body)
	if _, ok := payload["obfuscation_params"]; ok {
		t.Errorf("a create that filled nothing invented obfuscation_params: %v", payload)
	}
	if got, want := payload["dns_via_server"], true; got != want {
		t.Errorf("dns_via_server = %v, want %v: the form's default is the server's own forwarder", got, want)
	}
}
