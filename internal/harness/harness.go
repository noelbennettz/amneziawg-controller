// Package harness is a scripted installation: it beats, takes work and reports
// results, over the same wire the real one speaks. Tests use it instead of the
// outside world, and it is the only way a test talks to an installation.
//
// It copies the installation's behaviour that the controller depends on: the
// environment credential is a join key that is exchanged for one issued in a
// reply, an issued credential outranks the environment until the environment
// changes, an id is executed once, and a command past its expiry is answered
// with an error rather than run.
package harness

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"amneziawg-controller/internal/contract"
)

// Responder is what the fake installation's own API does with a request.
type Responder func(method, path string, body []byte) (int, []byte)

// Installation is one scripted box.
type Installation struct {
	// URL is the panel's endpoint.
	URL string
	// Client is the HTTP client; a test may replace it with one that fails.
	Client *http.Client

	// EnvToken is what the operator put in WEB_UI_CONTROLLER_TOKEN. Changing
	// it is how an installation enrols again.
	EnvToken string
	// StoredToken is what the panel issued, and StoredFor the EnvToken that
	// earned it.
	StoredToken string
	StoredFor   string

	// Document is what the beat carries. Tests set its fields.
	Document contract.InstanceInfo
	// Respond answers a command. Nil means every request succeeds with {}.
	Respond Responder

	// Results are the answers the next beat carries until the panel takes
	// them; Executed is the installation's memory of ids.
	Results  []contract.ControllerResult
	Executed map[string]contract.ControllerResult
	// Ran is every command the fake actually executed, in order, so a test can
	// assert that a re-offer did not run twice.
	Ran []string

	// now lets a test move the clock for expiry.
	Now func() time.Time
}

// New returns a scripted installation holding the contract's current revision
// and a document that beats.
func New(url, credential, instanceID string) *Installation {
	return &Installation{
		URL:      url,
		Client:   &http.Client{Timeout: 40 * time.Second},
		EnvToken: credential,
		Document: contract.InstanceInfo{
			InstanceID:    instanceID,
			APIVersion:    contract.APIVersion,
			Version:       "test",
			Commit:        "0000000",
			UptimeSeconds: 1,
			Capabilities:  []string{"servers", "clients", "traffic", "settings", "diagnostics", "backup"},
			Controller: contract.InstanceController{
				Enabled:   false,
				Mode:      "push",
				Heartbeat: true,
				RPC:       true,
				Scopes:    []string{"instance", "servers", "clients", "traffic", "diagnostics"},
			},
		},
		Executed: map[string]contract.ControllerResult{},
		Now:      time.Now,
	}
}

// credential is what goes on the next beat: the issued one while the
// environment is unchanged, and the environment's otherwise.
func (i *Installation) credential() string {
	if i.StoredToken != "" && i.StoredFor == i.EnvToken {
		return i.StoredToken
	}
	return i.EnvToken
}

// Beat posts one beat and returns the reply and its status. waitSeconds is what
// the installation is willing to hold the request for; 25 is what the real one
// asks for.
func (i *Installation) Beat(waitSeconds int) (*contract.ControllerWork, int, error) {
	beat := contract.ControllerBeat{
		InstanceInfo: i.Document,
		WaitSeconds:  waitSeconds,
		Results:      append([]contract.ControllerResult(nil), i.Results...),
	}
	body, err := json.Marshal(beat)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequest(http.MethodPost, i.URL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+i.credential())

	resp, err := i.Client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("beat refused: %s: %s", resp.Status, bytes.TrimSpace(raw))
	}
	// The panel has the results now: they do not go out again.
	i.Results = nil

	work := &contract.ControllerWork{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, work); err != nil {
			return nil, resp.StatusCode, fmt.Errorf("reply is not JSON: %w", err)
		}
	}
	if work.Token != "" && work.Token != i.credential() {
		i.StoredToken, i.StoredFor = work.Token, i.EnvToken
	}
	return work, resp.StatusCode, nil
}

// Run executes the work of one reply and queues the answers for the next beat,
// with the installation's own rules: an id runs once, a command past its
// expiry is not run.
func (i *Installation) Run(commands []contract.ControllerCommand) {
	for _, command := range commands {
		if done, ok := i.Executed[command.ID]; ok {
			i.Results = append(i.Results, done)
			continue
		}
		result := i.execute(command)
		i.Executed[command.ID] = result
		i.Results = append(i.Results, result)
	}
}

func (i *Installation) execute(command contract.ControllerCommand) contract.ControllerResult {
	result := contract.ControllerResult{ID: command.ID}
	if command.ID == "" {
		result.Error = "a command with no id cannot be answered twice"
		return result
	}
	if command.Expires > 0 && float64(i.Now().Unix()) > command.Expires {
		result.Error = "expired"
		return result
	}
	var body []byte
	if command.Body != "" {
		decoded, err := base64.StdEncoding.DecodeString(command.Body)
		if err != nil {
			result.Error = "the body is not base64"
			return result
		}
		body = decoded
	}
	i.Ran = append(i.Ran, command.Method+" "+command.Path)

	respond := i.Respond
	if respond == nil {
		respond = func(string, string, []byte) (int, []byte) { return http.StatusOK, []byte(`{}`) }
	}
	status, out := respond(command.Method, command.Path, body)
	result.Status = status
	result.Body = base64.StdEncoding.EncodeToString(out)
	return result
}
