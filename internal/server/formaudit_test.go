package server

import (
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The forms are the panel's whole write surface: every button is one, and a
// typo in an action, a missing CSRF field or a control with no name is an
// operator pressing a button that cannot work. These tests read the templates
// themselves, so a new form is audited the moment it is written.
var (
	formBlock  = regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`)
	control    = regexp.MustCompile(`(?s)<(input|select|textarea)\b([^>]*)>`)
	optionTag  = regexp.MustCompile(`(?s)<option\b([^>]*)>`)
	actionTag  = regexp.MustCompile(`\baction\s*=\s*"([^"]*)"`)
	methodTag  = regexp.MustCompile(`\bmethod\s*=\s*"([^"]*)"`)
	nameTag    = regexp.MustCompile(`\bname\s*=\s*"([^"]*)"`)
	typeTag    = regexp.MustCompile(`\btype\s*=\s*"([^"]*)"`)
	valueTag   = regexp.MustCompile(`\bvalue\s*=\s*"([^"]*)"`)
	routeParam = regexp.MustCompile(`:[A-Za-z]+`)
)

// controlTypes is every input type the panel writes. A type outside it is
// either a typo or a control nobody has styled.
var controlTypes = map[string]bool{
	"hidden": true, "text": true, "password": true, "number": true,
	"checkbox": true, "radio": true, "datetime-local": true,
}

// TestEveryFormInTheTemplatesIsWellFormed walks every template and fails on a
// form that cannot be submitted: no method or action, no CSRF field, a control
// with no name, a checkbox with no value, a select with no options, a boolean
// select whose values the handler would refuse, or an action no route serves.
func TestEveryFormInTheTemplatesIsWellFormed(t *testing.T) {
	srv, _, _, _ := newPanel(t)
	posts := postRoutes(srv)

	forms := 0
	err := fs.WalkDir(viewFS, "views", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		raw, err := viewFS.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(raw)
		blocks := formBlock.FindAllStringSubmatch(src, -1)
		if got, want := strings.Count(src, "<form"), len(blocks); got != want {
			t.Errorf("%s: %d <form> tags but %d closed blocks: a form is nested or unterminated", path, got, want)
		}
		for _, block := range blocks {
			forms++
			auditForm(t, path, block[1], block[2], posts)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the views: %v", err)
	}
	if forms < 20 {
		t.Errorf("found %d forms; the panel has more than that, so the scan is wrong", forms)
	}
}

func auditForm(t *testing.T, path, head, body string, posts []string) {
	t.Helper()
	method := methodTag.FindStringSubmatch(head)
	if method == nil || strings.ToLower(method[1]) != "post" {
		t.Errorf("%s: a form is %v, want method=\"post\"", path, method)
	}
	action := actionTag.FindStringSubmatch(head)
	if action == nil || strings.TrimSpace(action[1]) == "" {
		t.Errorf("%s: a form has no action: %s", path, strings.TrimSpace(head))
		return
	}
	if action[1] == "{{.Path}}" {
		// The first-run page posts to the address it was reached on; the
		// view fills it from the request, and setup.html is the only form
		// that does this.
		if path != "views/setup.html" {
			t.Errorf("%s: a form posts to the page's own path; only the first-run page does", path)
		}
	} else if !servesAction(action[1], posts) {
		t.Errorf("%s: form action %q is not a POST route", path, action[1])
	}
	if !strings.Contains(body, `name="csrf"`) {
		t.Errorf("%s: the form for %s carries no CSRF field", path, action[1])
	}

	seen := map[string]bool{}
	for _, match := range control.FindAllStringSubmatch(body, -1) {
		kind, attrs := match[1], match[2]
		name := nameTag.FindStringSubmatch(attrs)
		if name == nil || name[1] == "" {
			t.Errorf("%s: a %s in the form for %s has no name", path, kind, action[1])
			continue
		}
		// A group of radios shares one name on purpose; every other control
		// is one field under one name.
		isRadio := kind == "input" && strings.Contains(attrs, `type="radio"`)
		if seen[name[1]] && !isRadio {
			t.Errorf("%s: the form for %s carries the field %q twice", path, action[1], name[1])
		}
		seen[name[1]] = true

		switch kind {
		case "input":
			typ := typeTag.FindStringSubmatch(attrs)
			if typ == nil || !controlTypes[typ[1]] {
				t.Errorf("%s: input %q has type %v", path, name[1], typ)
			}
			if typ != nil && typ[1] == "checkbox" && valueTag.FindStringSubmatch(attrs) == nil {
				t.Errorf("%s: checkbox %q has no value, so a tick sends nothing", path, name[1])
			}
			if typ != nil && typ[1] == "datetime-local" && name[1] != "suspend_at" {
				t.Errorf("%s: datetime-local %q is not the expiry the handler reads", path, name[1])
			}
		case "select":
			auditSelect(t, path, name[1], body)
		}
	}
}

// auditSelect checks the option values a select can submit. The three boolean
// switches are read by formBool, which knows "", "true" and "false" - any other
// option value is a 400 the operator could not have avoided.
func auditSelect(t *testing.T, path, name, body string) {
	t.Helper()
	options := optionTag.FindAllStringSubmatch(body, -1)
	if len(options) == 0 {
		t.Errorf("%s: select %q has no options", path, name)
		return
	}
	boolean := map[string]bool{"obfuscation": true, "auto_start": true, "dns_via_server": true}[name]
	for _, option := range options {
		value := valueTag.FindStringSubmatch(option[1])
		if value == nil {
			// No value attribute: the option's text is submitted. That is
			// the console's method list, where "GET" is the value.
			continue
		}
		if boolean && value[1] != "" && value[1] != "true" && value[1] != "false" {
			t.Errorf("%s: select %q can submit %q, which formBool refuses", path, name, value[1])
		}
	}
}

// postRoutes is the router's own table: the paths a form may post to.
func postRoutes(srv *Server) []string {
	var out []string
	for _, route := range srv.App().GetRoutes(true) {
		if route.Method == http.MethodPost {
			out = append(out, route.Path)
		}
	}
	// The first-run form posts to {{.Path}}, which the view fills from the
	// request; the route is the constant setupPath.
	return append(out, setupPath)
}

// servesAction reports whether a template action reaches a registered route.
// A segment is matched when both sides are literal and equal, or when either
// side is a parameter (or a template expression) and therefore anything.
func servesAction(action string, routes []string) bool {
	for _, route := range routes {
		if routeSegmentsMatch(action, route) {
			return true
		}
	}
	return false
}

func routeSegmentsMatch(action, route string) bool {
	want := strings.Split(strings.Trim(route, "/"), "/")
	got := strings.Split(strings.Trim(action, "/"), "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if isWildcard(want[i]) || isWildcard(got[i]) {
			continue
		}
		if want[i] != got[i] {
			return false
		}
	}
	return true
}

func isWildcard(segment string) bool {
	return strings.HasPrefix(segment, ":") || strings.Contains(segment, "{{")
}

func normaliseRoute(path string) string {
	return routeParam.ReplaceAllString(path, "*")
}

// templateFormActions is every route the templates post to. The behaviour test
// below exercises each one; a form added without a case fails here rather than
// shipping untried.
func templateFormActions(t *testing.T, routes []string) []string {
	t.Helper()
	set := map[string]bool{}
	err := fs.WalkDir(viewFS, "views", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		raw, err := viewFS.ReadFile(path)
		if err != nil {
			return err
		}
		for _, block := range formBlock.FindAllStringSubmatch(string(raw), -1) {
			action := actionTag.FindStringSubmatch(block[1])
			if action == nil {
				continue
			}
			for _, route := range routes {
				if routeSegmentsMatch(action[1], route) {
					set[normaliseRoute(route)] = true
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the views: %v", err)
	}
	out := make([]string, 0, len(set))
	for action := range set {
		out = append(out, action)
	}
	sort.Strings(out)
	return out
}

// formCSRF is the hidden token every form carries.
var formCSRF = regexp.MustCompile(`name="csrf" value="([^"]*)"`)

// TestEveryRenderedFormCarriesTheLiveToken walks every page a signed-in
// operator can open and checks the forms as the browser receives them: the
// token in the field is the one in the cookie (a stale one is a 403 the
// operator would read as "reload the page"), every form has an action, and the
// page has forms at all - a template that rendered none would pass a markup
// check and lose the operator's buttons.
func TestEveryRenderedFormCarriesTheLiveToken(t *testing.T) {
	_, st, _, raw := newPanel(t)
	client, jar := browser(t, raw)
	signIn(t, client, jar)
	rowID, sid, _ := enrolledBox(t, st, raw)
	csrf := cookieValue(jar, csrfCookie)

	pages := []string{"/", "/keys", "/events", "/users", "/account"}
	for _, section := range installationSections {
		page := "/installations/" + rowID
		if section != "summary" {
			page += "/" + section
		}
		pages = append(pages, page)
	}
	for _, section := range serverSections {
		pages = append(pages, serverPagePath(rowID, sid, section))
	}
	for _, page := range pages {
		status, _, body := getBody(t, client, page)
		if status != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", page, status)
		}
		forms := formBlock.FindAllStringSubmatch(body, -1)
		if len(forms) < 2 {
			t.Errorf("%s renders %d forms; the shell alone carries two", page, len(forms))
		}
		for _, form := range forms {
			action := actionTag.FindStringSubmatch(form[1])
			if action == nil {
				t.Errorf("%s: a rendered form has no action", page)
				continue
			}
			values := formCSRF.FindAllStringSubmatch(form[2], -1)
			if len(values) != 1 {
				t.Errorf("%s: the form for %s carries %d CSRF fields, want 1", page, action[1], len(values))
				continue
			}
			if values[0][1] != csrf {
				t.Errorf("%s: the form for %s carries a token that is not the cookie's", page, action[1])
			}
		}
	}

	// The first-run page has its own cookie and its own token, and the switch
	// in the bar must return to the link rather than to a spent address.
	_, bare, bareRaw := barePanel(t)
	token := beginSetup(t, bare)
	setupClient, setupJar := browser(t, bareRaw)
	status, _, body := getBody(t, setupClient, "/setup?token="+token)
	if status != http.StatusOK {
		t.Fatalf("GET /setup with its token = %d, want 200", status)
	}
	setupCSRF := cookieValue(setupJar, csrfCookie)
	for _, form := range formBlock.FindAllStringSubmatch(body, -1) {
		values := formCSRF.FindAllStringSubmatch(form[2], -1)
		if len(values) != 1 || values[0][1] != setupCSRF {
			t.Errorf("a first-run form does not carry the live token: %q", form[1])
		}
		if strings.Contains(form[2], `name="token"`) && !strings.Contains(form[2], `value="`+token+`"`) {
			t.Error("the first-run form does not carry the link's token")
		}
	}
	if !strings.Contains(body, `name="back" value="/setup?token=`+token+`"`) {
		t.Error("the theme switch on the first-run page does not return to the link")
	}
}
