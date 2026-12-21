package adt

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// --- Service Binding Publish/Unpublish Operations ---

// PublishResult represents the result of a publish/unpublish operation.
type PublishResult struct {
	Severity  string `json:"severity"`
	ShortText string `json:"shortText"`
	LongText  string `json:"longText"`
}

// PublishServiceBinding publishes a service binding to make it available as OData service.
// Supports OData V4 (UI & Web API) and OData V2 bindings.
// serviceName is the service binding name (e.g., "ZTRAVEL_SB")
// serviceVersion is typically "0001"
func (c *Client) PublishServiceBinding(ctx context.Context, serviceName string, serviceVersion string) (*PublishResult, error) {
	return c.publishUnpublishServiceBinding(ctx, "publishjobs", serviceName, serviceVersion)
}

// UnpublishServiceBinding unpublishes a service binding.
func (c *Client) UnpublishServiceBinding(ctx context.Context, serviceName string, serviceVersion string) (*PublishResult, error) {
	return c.publishUnpublishServiceBinding(ctx, "unpublishjobs", serviceName, serviceVersion)
}

type publishTarget struct {
	path  string
	query url.Values
}

func (c *Client) publishUnpublishServiceBinding(ctx context.Context, action, serviceName, serviceVersion string) (*PublishResult, error) {
	// Publishing or unpublishing activates or removes an OData service in
	// the gateway: an object change, gated through checkMutation so --read-only,
	// --disallowed-ops, and --allowed-packages all apply before any write.
	opName := "PublishServiceBinding"
	if action == "unpublishjobs" {
		opName = "UnpublishServiceBinding"
	}
	if err := c.checkSafety(OpUpdate, opName); err != nil {
		return nil, err
	}
	serviceName = strings.ToUpper(strings.TrimSpace(serviceName))
	if serviceName == "" {
		return nil, fmt.Errorf("%s: service_name is required", opName)
	}
	bindingURL := GetObjectURL(ObjectTypeSRVB, serviceName, "")
	if err := c.checkMutation(ctx, MutationContext{
		Op:        OpUpdate,
		OpName:    opName,
		ObjectURL: bindingURL,
	}); err != nil {
		return nil, err
	}
	serviceVersion = strings.TrimSpace(serviceVersion)
	if serviceVersion == "" {
		serviceVersion = "0001"
	}

	body := fmt.Sprintf(`<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core">
  <adtcore:objectReference adtcore:name="%s"/>
</adtcore:objectReferences>`, escapeXML(serviceName))

	// Read binding metadata to discover SAP-advertised publish/unpublish links
	// and OData protocol version (V4 UI, V4 Web API, or V2).
	// Fail closed on transport/auth/5xx errors; tolerate 404 or non-SRVB XML
	// only when the binding metadata endpoint itself is absent.
	sb, sbErr := c.GetSRVB(ctx, serviceName)
	if sbErr != nil && !IsNotFoundError(sbErr) {
		var apiErr *APIError
		if errors.As(sbErr, &apiErr) {
			return nil, fmt.Errorf("%s service binding: reading binding metadata: %w", action, sbErr)
		}
		// Non-APIError (e.g. unexpected XML shape on older/minimal SAP responses):
		// fall back to protocol endpoints rather than blocking publishing.
		sb = nil
	}
	targets := buildPublishTargets(action, bindingURL, serviceName, serviceVersion, sb)

	var lastErr error
	for _, target := range targets {
		resp, err := c.transport.Request(ctx, target.path, &RequestOptions{
			Method:      http.MethodPost,
			Query:       target.query,
			Body:        []byte(body),
			ContentType: "application/xml",
			Accept:      "application/*",
		})
		if isUnsupportedMediaType(err) {
			resp, err = c.transport.Request(ctx, target.path, &RequestOptions{
				Method:      http.MethodPost,
				Query:       target.query,
				Body:        []byte(body),
				ContentType: "application/*",
				Accept:      "application/*",
			})
		}
		if err == nil {
			return parsePublishResult(resp.Body)
		}
		lastErr = err
		if !isPublishEndpointFallbackStatus(err) {
			break
		}
	}

	return nil, fmt.Errorf("%s service binding: %w", action, lastErr)
}

func buildPublishTargets(action, bindingURL, serviceName, serviceVersion string, sb *ServiceBinding) []publishTarget {
	var targets []publishTarget
	seen := map[string]bool{}
	add := func(rawPath string, fromLink bool) {
		rawPath = strings.TrimSpace(rawPath)
		if rawPath == "" {
			return
		}
		u, err := url.Parse(rawPath)
		if err != nil {
			return
		}
		// Never allow links to smuggle an external scheme/host or query-only path.
		if fromLink && (u.Scheme != "" || u.Host != "" || u.Path == "") {
			return
		}
		p := u.Path
		if !strings.HasPrefix(p, "/") {
			if bindingURL == "" {
				return
			}
			base, berr := url.Parse(bindingURL + "/")
			if berr != nil {
				return
			}
			resolved := base.ResolveReference(u)
			if resolved.Scheme != "" || resolved.Host != "" {
				return
			}
			p = resolved.Path
		}
		p = strings.TrimSuffix(p, "/")
		// Restrict link-discovered POST targets strictly to /sap/bc/adt/businessservices/
		// and refuse dot-segment traversal or stray escapes.
		if fromLink {
			if !strings.HasPrefix(strings.ToLower(p), "/sap/bc/adt/businessservices/") {
				return
			}
			if validateGatedObjectURL(p) != nil {
				return
			}
		}

		q := url.Values{}
		for k, vals := range u.Query() {
			for _, v := range vals {
				q.Add(k, v)
			}
		}
		// Always enforce the caller's service name and version so an untrusted
		// link query cannot redirect the publish to a different service.
		q.Set("servicename", serviceName)
		q.Set("serviceversion", serviceVersion)

		key := p + "?" + q.Encode()
		if seen[key] {
			return
		}
		seen[key] = true
		targets = append(targets, publishTarget{path: p, query: q})
	}

	// 1. Prefer the <atom:link> returned in the binding XML payload.
	if sb != nil {
		if action == "publishjobs" && sb.PublishLink != "" {
			add(sb.PublishLink, true)
		} else if action == "unpublishjobs" && sb.UnpublishLink != "" {
			add(sb.UnpublishLink, true)
		}
	}

	// 2. Protocol-specific fallback (OData V4 for both UI and Web API, or OData V2).
	v4Path := fmt.Sprintf("/sap/bc/adt/businessservices/odatav4/%s", action)
	v2Path := fmt.Sprintf("/sap/bc/adt/businessservices/odatav2/%s", action)
	if sb != nil && strings.EqualFold(sb.BindingVersion, "V4") {
		add(v4Path, false)
		add(v2Path, false)
	} else {
		add(v2Path, false)
		add(v4Path, false)
	}

	return targets
}

func isPublishEndpointFallbackStatus(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusNotFound ||
			apiErr.StatusCode == http.StatusMethodNotAllowed ||
			apiErr.StatusCode == http.StatusUnsupportedMediaType
	}
	return false
}

func parsePublishResult(data []byte) (*PublishResult, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return &PublishResult{
			Severity:  "OK",
			ShortText: "Service binding operation completed",
		}, nil
	}

	type publishData struct {
		Severity  string `xml:"SEVERITY"`
		ShortText string `xml:"SHORT_TEXT"`
		LongText  string `xml:"LONG_TEXT"`
	}
	type values struct {
		Data publishData `xml:"DATA"`
	}
	type abapResponse struct {
		Values values `xml:"values"`
	}

	var resp abapResponse
	if err := xml.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parsing publish response: %w", err)
	}

	return &PublishResult{
		Severity:  resp.Values.Data.Severity,
		ShortText: resp.Values.Data.ShortText,
		LongText:  resp.Values.Data.LongText,
	}, nil
}
