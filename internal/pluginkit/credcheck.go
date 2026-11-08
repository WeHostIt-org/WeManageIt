package pluginkit

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Checks for credential types' auth entries (plugin API 7).

// azureVersion is an x-ms-version date.
var azureVersion = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// pathPattern is a dot path into a JSON answer.
var pathPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){0,9}$`)

// credentialAuthProblems checks a credential type's auth entries.
func credentialAuthProblems(w string, c CredentialType, f map[string]Field, bad func(string, ...any)) {
	if len(c.Auth) > 4 {
		bad("%s: up to 4 auth entries, applied in order", w)
	}
	held, signs := 0, 0
	for i, a := range c.Auth {
		aw := w + " auth"
		if len(c.Auth) > 1 {
			aw = fmt.Sprintf("%s auth %d", w, i+1)
		}
		// names checks a template's {field}s; a secret value must name a
		// secret field.
		names := func(name, v string, secret bool) {
			for _, sm := range templateField.FindAllStringSubmatch(v, -1) {
				x, ok := f[sm[1]]
				switch {
				case !ok:
					bad("%s: %s names %q, which is not a field of the credential", aw, name, sm[1])
				case secret && x.Type != "secret":
					bad("%s: %s names %q, which must be a secret field", aw, name, sm[1])
				}
			}
			if secret && !templateField.MatchString(v) {
				bad("%s: %s must name a secret field, as {field}", aw, name)
			}
		}
		field := func(name, v string, secret bool) {
			if v == "" {
				bad("%s: %s is required for %s", aw, name, a.Type)
				return
			}
			names(name, v, secret)
		}
		if a.Host != "" || a.When != nil || a.TokenURL.URL != "" || a.TokenURL.Field != "" || a.Login != "" {
			bad("%s: host, when, tokenUrl and login are for connection auth", aw)
		}
		signing := slices.Contains(SigningTypes, a.Type)
		if a.Type != "token-exchange" && a.Exchange != nil {
			bad("%s: exchange is for token-exchange", aw)
		}
		if !signing && a.Sign != nil {
			bad("%s: sign is for %s", aw, strings.Join(SigningTypes, ", "))
		}
		if a.Type != "token-exchange" && !signing && (a.In != "" || a.Prefix != nil) {
			bad("%s: in and prefix say where a token or a signature goes", aw)
		}
		if signing {
			signs++
			if i != len(c.Auth)-1 {
				bad("%s: a signature comes last, so it covers what the other entries add", aw)
			}
		}
		switch a.Type {
		case "bearer":
			field("token", a.Token, true)
		case "header":
			if !headerPattern.MatchString(a.Name) || strings.EqualFold(a.Name, "host") || strings.EqualFold(a.Name, "cookie") {
				bad("%s: name is a header name of letters, digits and hyphens, not Host or Cookie", aw)
			}
			field("value", a.Value, true)
		case "query", "body":
			if !paramNamePattern.MatchString(a.Name) {
				bad("%s: name is a parameter name of letters, digits, hyphens and underscores", aw)
			}
			field("value", a.Value, true)
		case "basic":
			// An empty username is allowed: Lemlist takes the key as the
			// password alone.
			if a.Username != "" {
				field("username", a.Username, false)
			}
			field("password", a.Password, true)
		case "token-exchange":
			held++
			if a.Exchange == nil {
				bad("%s: exchange says how to sign in", aw)
				break
			}
			exchangeProblems(aw, c, a.Exchange, f, names, bad)
			heldTargetProblems(aw, a, bad)
		case "hmac", "jwt", "aws-sigv4", "azure-shared-key", "snowflake-jwt":
			if a.Sign == nil {
				bad("%s: sign says how to sign each request", aw)
				break
			}
			signProblems(aw, a, f, names, bad)
			if slices.Contains(CloudSigningTypes, a.Type) {
				if a.Name != "" || a.In != "" || a.Prefix != nil || a.Value != "" || a.Token != "" {
					bad("%s: %s sets Authorization itself; name, in, prefix, value and token are not used", aw, a.Type)
				}
			} else {
				heldTargetProblems(aw, a, bad)
			}
		default:
			bad("%s: type is %s; OAuth2 clients use oauth2", aw, strings.Join(CredentialAuthTypes, ", "))
		}
	}
	if held > 1 {
		bad("%s: one token-exchange entry", w)
	}
	if signs > 1 {
		bad("%s: one signing entry", w)
	}
}

// signProblems checks how an entry signs each request.
func signProblems(aw string, a Auth, f map[string]Field, names func(string, string, bool), bad func(string, ...any)) {
	s := a.Sign
	// plain checks a template that is sent as it is: it may read the
	// request's parts and fields, but no secret.
	signed := func(name, v string, secretsToo bool) {
		for _, sm := range signedTemplate.FindAllStringSubmatch(v, -1) {
			if part, ok := strings.CutPrefix(sm[1], "request."); ok {
				if !slices.Contains(RequestParts, part) {
					bad("%s: %s names {request.%s}; the request's parts are %s", aw, name, part, strings.Join(RequestParts, ", "))
				}
				continue
			}
			x, ok := f[sm[1]]
			switch {
			case !ok:
				bad("%s: %s names %q, which is not a field of the credential", aw, name, sm[1])
			case !secretsToo && x.Type == "secret":
				bad("%s: %s names %q, a secret; it would be sent as it is", aw, name, sm[1])
			}
		}
	}
	if s.Key == "" {
		bad("%s: sign.key names the secret field that holds the key", aw)
	} else {
		names("sign.key", s.Key, true)
	}
	if len(s.Split) > 1 {
		bad("%s: sign.split is one character", aw)
	}
	if len(s.Headers) > 10 {
		bad("%s: sign.headers: up to 10", aw)
	}
	for k, v := range s.Headers {
		if !headerPattern.MatchString(k) || slices.Contains([]string{"host", "cookie", "authorization", "content-length", "transfer-encoding"}, strings.ToLower(k)) {
			bad("%s: sign.headers %q: a header name other than Host, Cookie, Authorization and lengths", aw, k)
		}
		signed("sign.headers "+k, v, false)
	}
	cloud := s.AccessKeyID != "" || s.SessionToken != "" || s.Region != "" || s.Service != "" || s.Account != "" || s.User != "" || s.Variant != "" || s.Version != ""
	if cloud && !slices.Contains(CloudSigningTypes, a.Type) {
		bad("%s: accessKeyId, sessionToken, region, service, account, user, variant and version are for %s", aw, strings.Join(CloudSigningTypes, ", "))
	}
	jose := s.KeyID != "" || s.Issuer != "" || s.Subject != "" || s.Audience != "" || len(s.Claims) > 0 || s.Split != ""
	if slices.Contains(CloudSigningTypes, a.Type) && (s.Message != "" || s.Encoding != "" || s.Algorithm != "" || jose || s.KeyEncoding != "") {
		bad("%s: %s signs as its cloud does; algorithm, keyEncoding, split, message, encoding, keyId, issuer, subject, audience and claims are not used", aw, a.Type)
	}
	switch a.Type {
	case "aws-sigv4":
		if s.AccessKeyID == "" {
			bad("%s: sign.accessKeyId names the field that holds the access key ID", aw)
		}
		signed("sign.accessKeyId", s.AccessKeyID, true)
		if s.SessionToken != "" {
			names("sign.sessionToken", s.SessionToken, true)
		}
		signed("sign.region", s.Region, false)
		signed("sign.service", s.Service, false)
		if s.TTL != "" || s.Variant != "" || s.Version != "" || s.Account != "" || s.User != "" {
			bad("%s: ttl, variant, version, account and user are not used by aws-sigv4", aw)
		}
	case "azure-shared-key":
		if s.Variant != "" && !slices.Contains(AzureVariants, s.Variant) {
			bad("%s: sign.variant is %s", aw, strings.Join(AzureVariants, ", "))
		}
		if s.Account == "" && s.Variant != "cosmos" {
			bad("%s: sign.account names the storage account", aw)
		}
		signed("sign.account", s.Account, false)
		if s.Version != "" && !azureVersion.MatchString(s.Version) {
			bad("%s: sign.version is an x-ms-version date, such as 2023-11-03", aw)
		}
		if s.TTL != "" || s.AccessKeyID != "" || s.SessionToken != "" || s.Region != "" || s.Service != "" || s.User != "" {
			bad("%s: ttl, accessKeyId, sessionToken, region, service and user are not used by azure-shared-key", aw)
		}
	case "snowflake-jwt":
		if s.Account == "" || s.User == "" {
			bad("%s: sign.account and sign.user name the Snowflake account and user", aw)
		}
		signed("sign.account", s.Account, false)
		signed("sign.user", s.User, false)
		if d, err := time.ParseDuration(s.TTL); s.TTL != "" && (err != nil || d < time.Minute || d > time.Hour) {
			bad("%s: sign.ttl is a duration from 1m to 1h", aw)
		}
		if s.AccessKeyID != "" || s.SessionToken != "" || s.Region != "" || s.Service != "" || s.Variant != "" || s.Version != "" {
			bad("%s: accessKeyId, sessionToken, region, service, variant and version are not used by snowflake-jwt", aw)
		}
	case "hmac":
		if s.Algorithm != "" && !slices.Contains(HMACAlgorithms, s.Algorithm) {
			bad("%s: sign.algorithm is %s", aw, strings.Join(HMACAlgorithms, ", "))
		}
		if s.KeyEncoding != "" && s.KeyEncoding != "utf8" && s.KeyEncoding != "hex" && s.KeyEncoding != "base64" {
			bad("%s: sign.keyEncoding is utf8 (the default), hex or base64", aw)
		}
		if s.Message == "" {
			bad("%s: sign.message is what is signed, such as {request.query}", aw)
		}
		signed("sign.message", s.Message, true)
		if s.Encoding != "" && s.Encoding != "base64" && s.Encoding != "hex" && s.Encoding != "base64url" {
			bad("%s: sign.encoding is base64 (the default), hex or base64url", aw)
		}
		if a.Name == "" {
			bad("%s: name is the header or query parameter the signature goes in", aw)
		}
		if s.KeyID != "" || s.Issuer != "" || s.Subject != "" || s.Audience != "" || len(s.Claims) > 0 || s.TTL != "" {
			bad("%s: keyId, issuer, subject, audience, claims and ttl are for jwt", aw)
		}
	case "jwt":
		alg := orDefault(s.Algorithm, "HS256")
		if !slices.Contains(JWTAlgorithms, alg) {
			bad("%s: sign.algorithm is %s", aw, strings.Join(JWTAlgorithms, ", "))
		}
		hs := strings.HasPrefix(alg, "HS")
		if hs && s.KeyEncoding != "" && s.KeyEncoding != "utf8" && s.KeyEncoding != "hex" && s.KeyEncoding != "base64" {
			bad("%s: sign.keyEncoding is utf8 (the default), hex or base64", aw)
		}
		if !hs && s.KeyEncoding != "" && s.KeyEncoding != "pem" {
			bad("%s: an %s key is a PEM private key", aw, alg)
		}
		if s.Message != "" || s.Encoding != "" {
			bad("%s: message and encoding are for hmac", aw)
		}
		if len(s.Claims) > 20 {
			bad("%s: sign.claims: up to 20", aw)
		}
		for k, v := range s.Claims {
			if k == "" || len(k) > 64 || k == "iat" || k == "exp" {
				bad("%s: sign.claims %q: a claim name; Core sets iat and exp", aw, k)
			}
			signed("sign.claims "+k, v, false)
		}
		for name, v := range map[string]string{"keyId": s.KeyID, "issuer": s.Issuer, "subject": s.Subject, "audience": s.Audience} {
			signed("sign."+name, v, false)
		}
		if d, err := time.ParseDuration(s.TTL); s.TTL != "" && (err != nil || d < time.Minute || d > time.Hour) {
			bad("%s: sign.ttl is a duration from 1m to 1h", aw)
		}
	}
}

// heldTargetProblems checks where a token or a signature goes.
func heldTargetProblems(aw string, a Auth, bad func(string, ...any)) {
	switch a.In {
	case "", "header":
		if a.Name != "" && (!headerPattern.MatchString(a.Name) || strings.EqualFold(a.Name, "host") || strings.EqualFold(a.Name, "cookie")) {
			bad("%s: name is a header name of letters, digits and hyphens, not Host or Cookie", aw)
		}
	case "query":
		if !paramNamePattern.MatchString(a.Name) {
			bad("%s: name is the query parameter's name", aw)
		}
	default:
		bad("%s: in is header or query", aw)
	}
	if a.Prefix != nil && (len(*a.Prefix) > 40 || strings.ContainsAny(*a.Prefix, "\r\n")) {
		bad("%s: prefix is up to 40 characters on one line", aw)
	}
	if a.Value != "" || a.Token != "" {
		bad("%s: value and token are not used; the token goes after prefix", aw)
	}
}

// exchangeProblems checks a token-exchange's sign-in.
func exchangeProblems(aw string, c CredentialType, x *TokenExchange, f map[string]Field, names func(string, string, bool), bad func(string, ...any)) {
	urlProblems(aw+" exchange", "url", x.URL, c.Hosts, f, bad)
	if m := strings.ToUpper(x.Method); m != "" && m != "POST" && m != "GET" && m != "PUT" {
		bad("%s exchange: method is POST (the default), PUT or GET", aw)
	}
	if x.BodyType != "" && x.BodyType != "json" && x.BodyType != "form" {
		bad("%s exchange: bodyType is json (the default) or form", aw)
	}
	if len(x.Body) > 20 || len(x.Headers) > 10 {
		bad("%s exchange: up to 20 body fields and 10 headers", aw)
	}
	for k, v := range x.Body {
		if k == "" || len(k) > 64 {
			bad("%s exchange: body field names are 1-64 characters", aw)
		}
		names("exchange body "+k, v, false)
	}
	for k, v := range x.Headers {
		if !headerPattern.MatchString(k) || slices.Contains([]string{"host", "cookie", "content-length", "transfer-encoding", "content-type"}, strings.ToLower(k)) {
			bad("%s exchange: header %q: a header name; Core sets Host, Cookie, Content-Type and lengths", aw, k)
		}
		names("exchange header "+k, v, false)
	}
	names("exchange username", x.Username, false)
	if x.Password != "" {
		names("exchange password", x.Password, true)
	}
	if !pathPattern.MatchString(x.Token) {
		bad("%s exchange: token is the path to the token in the answer, such as access_token or response.token", aw)
	}
	if x.ExpiresIn != "" && !pathPattern.MatchString(x.ExpiresIn) {
		bad("%s exchange: expiresIn is the path to the token's lifetime in seconds", aw)
	}
	if d, err := time.ParseDuration(x.TTL); x.TTL != "" && (err != nil || d < time.Minute || d > 24*time.Hour) {
		bad("%s exchange: ttl is a duration from 1m to 24h", aw)
	}
}

// urlProblems checks an address Core sends a credential's secrets to: a
// fixed https address on one of its hosts, or one that starts with a url
// field among its hosts ({url}/api/v1/auth). Other {field}s may fill in
// the path and query, never the host.
func urlProblems(w, name, v string, hosts []string, f map[string]Field, bad func(string, ...any)) {
	if v == "" {
		bad("%s: %s is required", w, name)
		return
	}
	for _, sm := range templateField.FindAllStringSubmatch(v, -1) {
		if _, ok := f[sm[1]]; !ok {
			bad("%s: %s names %q, which is not a field of the credential", w, name, sm[1])
		}
	}
	if strings.HasPrefix(v, "{") {
		end := strings.Index(v, "}")
		if end < 0 {
			bad("%s: %s has an unclosed {", w, name)
			return
		}
		base := v[:end+1]
		if x := f[strings.Trim(base, "{}")]; x.Type != "url" || !slices.Contains(hosts, base) {
			bad("%s: %s starts with %s, which must be a url field among the credential's hosts", w, name, base)
		}
		return
	}
	rest, ok := strings.CutPrefix(v, "https://")
	authority, _, _ := strings.Cut(rest, "/")
	if !ok || strings.ContainsAny(authority, "{}@?#") {
		bad("%s: %s is a fixed https address, or starts with a url field", w, name)
		return
	}
	u, err := url.Parse(templateField.ReplaceAllString(v, "x"))
	if err != nil || u.Host == "" {
		bad("%s: %s is a fixed https address, or starts with a url field", w, name)
		return
	}
	if !hostCovered(hosts, u.Host) {
		bad("%s: %s's host %s must be one of the credential's hosts", w, name, u.Host)
	}
}

// hostCovered says whether a fixed host is one of hosts, as written or
// under a *.domain.
func hostCovered(hosts []string, host string) bool {
	host = strings.ToLower(host)
	for _, h := range hosts {
		h = strings.ToLower(h)
		if h == host || strings.HasPrefix(h, "*.") && strings.HasSuffix(host, h[1:]) {
			return true
		}
	}
	return false
}
