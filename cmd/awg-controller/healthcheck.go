package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"time"
)

// healthcheckPath is the one endpoint that answers without credentials; the
// container's health check is why it exists.
const healthcheckPath = "/status"

// healthcheck asks the panel's own /status over loopback and reports whether it
// answered. It is a subcommand rather than a shell line in the Dockerfile
// because the scheme depends on how the panel is served: with TLS on, a plain
// wget against the panel can only ever fail, and the image has no curl to fall
// back on.
//
// The certificate is not verified: the connection is to 127.0.0.1, the
// certificate is either self-signed or issued for a public name, and a check
// that depends on DNS and a CA is a check that fails for reasons that are not
// the container's health.
//
// Under ACME the check carries the certificate's own name as SNI. autocert
// answers only for a name its policy allows, and a hello with an empty one is
// refused, which would mark every ACME container unhealthy.
func healthcheck(w io.Writer, cfg settings) error {
	scheme := "http"
	serverName := ""

	switch cfg.TLS.Mode {
	case tlsCert:
		scheme = "https"
	case tlsAcme:
		scheme = "https"
		serverName = cfg.TLS.Domain
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: serverName},
		},
	}
	url := fmt.Sprintf("%s://127.0.0.1:%d%s", scheme, cfg.Port, healthcheckPath)
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return fmt.Errorf("%s answered an empty body", url)
	}

	fmt.Fprintf(w, "%s: %s", url, body)

	return nil
}
