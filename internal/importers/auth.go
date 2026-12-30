package importers

import "strings"

// authFrom maps the common auth types to @auth tokens. get reads a field by
// any of the names the different clients use for it.
func (d *document) authFrom(kind, where string, get func(names ...string) string) []string {
	switch strings.ToLower(kind) {
	case "", "none", "noauth", "inherit":
		return nil
	case "basic":
		return []string{"basic", get("username"), get("password")}
	case "digest":
		return []string{"digest", get("username"), get("password")}
	case "bearer":
		token := get("token")
		if prefix := get("prefix"); prefix != "" && !strings.EqualFold(prefix, "bearer") {
			return []string{"apikey", "Authorization", prefix + " " + token}
		}
		return []string{"bearer", token}
	case "apikey":
		tokens := []string{"apikey", get("key"), get("value")}
		if strings.HasPrefix(strings.ToLower(get("in", "placement", "addTo")), "query") {
			tokens = append(tokens, "query")
		}
		return tokens
	case "awsv4", "iam":
		return keyed("aws",
			"access_key", get("accessKey", "accessKeyId"), "secret_key", get("secretKey", "secretAccessKey"),
			"region", get("region"), "service", get("service"), "session_token", get("sessionToken"))
	case "oauth2":
		return d.oauth(where, get)
	}
	d.warn("%q uses %s auth, which is not supported. The request was imported without it.", where, kind)
	return nil
}

func (d *document) oauth(where string, get func(names ...string) string) []string {
	grant := strings.ToLower(get("grant_type", "grantType"))
	switch grant {
	case "authorization_code_with_pkce":
		grant = "authorization_code"
	case "password_credentials", "resource_owner_password_credentials":
		grant = "password"
	}
	tokenURL := get("accessTokenUrl", "access_token_url")
	if tokenURL == "" || grant != "client_credentials" && grant != "password" && grant != "authorization_code" {
		if token := get("accessToken"); token != "" {
			d.warn("%q was imported with its current OAuth token. Set up @auth oauth2 to renew it automatically.", where)
			return []string{"bearer", token}
		}
		d.warn("%q uses an OAuth 2 setup that could not be converted. Add an @auth oauth2 line.", where)
		return nil
	}
	clientAuth := ""
	if strings.Contains(strings.ToLower(get("client_authentication", "credentialsPlacement", "credentials_placement")), "body") {
		clientAuth = "body"
	}
	return keyed("oauth2",
		"grant", grant, "token_url", tokenURL, "auth_url", onlyFor(grant, "authorization_code", get("authUrl", "authorizationUrl", "authorization_url")),
		"client_id", get("clientId", "client_id"), "client_secret", get("clientSecret", "client_secret"),
		"username", onlyFor(grant, "password", get("username")), "password", onlyFor(grant, "password", get("password")),
		"scope", get("scope"), "audience", get("audience"), "client_auth", clientAuth)
}

func onlyFor(grant, wanted, value string) string {
	if grant == wanted {
		return value
	}
	return ""
}

func keyed(kind string, pairs ...string) []string {
	tokens := []string{kind}
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			tokens = append(tokens, pairs[i]+"="+pairs[i+1])
		}
	}
	return tokens
}
