// SPDX-License-Identifier: BUSL-1.1

package redact_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
)

const jwt = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9." +
	"eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"

// pem assembles a private key block at run time, so the source holds no key
// shape for a secret scanner to flag.
func pem(kind, body string) string {
	const dashes = "-----"
	label := kind + "PRIVATE KEY" + dashes
	return dashes + "BEGIN " + label + "\n" + body + "\n" + dashes + "END " + label
}

// The cases carried over from seed's and stem's internal/logging and niac's
// internal/support are the floor: nothing any of them removed may survive.
func TestString(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		// Passwords and assigned credentials.
		{"password in a query", "user login failed with password=secret123", "user login failed with password=[REDACTED]"},
		{"password with a colon", "password: hunter2", "password: [REDACTED]"},
		{"value on the next line", "password:\nhunter2", "password:\n[REDACTED]"},
		{"yaml value on the next line", "secret:\n  s3cr3t-value\nname: x", "secret:\n  [REDACTED]\nname: x"},
		{"yaml sequence under a credential name", "community_includes:\n  - community: x\n", "community_includes:\n  - community: [REDACTED]\n"},
		{"yaml mapping under a credential name", "auth:\n  token: abc\n  user: bob\n", "auth:\n  token: [REDACTED]\n  user: bob\n"},
		{"snmpv3 auth protocol is not a secret", "auth_protocol: sha\nauth_password: x", "auth_protocol: sha\nauth_password: [REDACTED]"},
		{"password variable name is not a secret", "password_env: NIAC_SSH_PASSWORD", "password_env: NIAC_SSH_PASSWORD"},
		{"email before a pair", "user@example.com password=hunter2", "[REDACTED] password=[REDACTED]"},
		{"host before a pair", "host.example.com token=abc", "host.example.com token=[REDACTED]"},
		{"email glued to a pair", "a@example.com;token=abc", "[REDACTED];token=[REDACTED]"},
		{"password, mixed case, no space", "Password:secret", "Password:[REDACTED]"},
		{"passwd", "PASSWD=v4", "PASSWD=[REDACTED]"},
		{"pwd", "pwd=test", "pwd=[REDACTED]"},
		{"prefixed name", "db_password=s3cret&user=bob", "db_password=[REDACTED]&user=bob"},
		{"token", "token=abc123def", "token=[REDACTED]"},
		{"auth naming a bearer token", "auth=bearer_token", "auth=[REDACTED]"},
		{"api_key", "api_key=v1", "api_key=[REDACTED]"},
		{"api-key", "api-key=v2", "api-key=[REDACTED]"},
		{"API_KEY", "API_KEY=v3", "API_KEY=[REDACTED]"},
		{"secret", "secret=classified", "secret=[REDACTED]"},
		{"client secret", "client_secret=abc.def", "client_secret=[REDACTED]"},
		{"refresh token", "refresh_token=r-123", "refresh_token=[REDACTED]"},
		{"prefixed private key", "ssh_private_key=v5", "ssh_private_key=[REDACTED]"},
		{"credentials", "credentials: u:p", "credentials: [REDACTED]"},
		{"passphrase", "passphrase=open sesame", "passphrase=[REDACTED] sesame"},
		{"shared secret", "shared_secret=k", "shared_secret=[REDACTED]"},
		{"pin", "pin=1234", "pin=[REDACTED]"},
		{"prefixed pin", "user_pin=1234", "user_pin=[REDACTED]"},
		{"pin inside a word", "spin=3", "spin=3"},
		{"client id is public", "clientId=abc", "clientId=abc"},
		{"aws access key id", "aws_access_key_id=AKID", "aws_access_key_id=[REDACTED]"},
		{"glued token name", "csrftoken=abc", "csrftoken=[REDACTED]"},
		{"camel pwd", "userPwd=abc", "userPwd=[REDACTED]"},
		{"session token", "session_token=abc", "session_token=[REDACTED]"},
		{"glued pwd", "dbpwd=abc", "dbpwd=[REDACTED]"},
		{"camel pin", "userPin=1234", "userPin=[REDACTED]"},
		{"camel aws key id", "awsAccessKeyId=AKID", "awsAccessKeyId=[REDACTED]"},
		{"plural", "tokens=a,b", "tokens=[REDACTED]"},
		{"mid-word", "dbPasswordHash: x", "dbPasswordHash: [REDACTED]"},
		{"dotted name", "snmp.community=public", "snmp.community=[REDACTED]"},
		{"license key", "licenseKey=ABCD-EFGH", "licenseKey=[REDACTED]"},
		{"webhook url", "alert webhook_url=https://hooks.example/XYZ sent", "alert webhook_url=[REDACTED] sent"},
		{"not a credential name", "spinner=3 author=bob oauth_provider=gh", "spinner=3 author=bob oauth_provider=gh"},
		{"aws secret", "aws_secret_access_key=ABC/def+123", "aws_secret_access_key=[REDACTED]"},
		{"community", `msg="get" community=unknown-to-us`, `msg="get" community=[REDACTED]`},
		{"json pair", `{"password":"hunter2","user":"bob"}`, `{"password":"[REDACTED]","user":"bob"}`},
		{"json pair with spaces", `{"token": "a b\"c"}`, `{"token": "[REDACTED]"}`},
		{"single-quoted", "secret='two words'", "secret='[REDACTED]'"},
		{"a comma does not end a value", "password=ab,cd", "password=[REDACTED]"},

		// Authorization schemes.
		{"bearer header", "Authorization: Bearer " + jwt, "Authorization: Bearer [REDACTED]"},
		{"bearer in a quoted value", `header="Bearer never-seen-token"`, `header="Bearer [REDACTED]"`},
		{"bearer after a credential name", "token: Bearer xyz", "token: Bearer [REDACTED]"},
		{"basic credential", "Basic dXNlcjpwYXNzd29yZA==", "Basic [REDACTED]"},
		{"basic credential, unpadded", "Basic dXNlcjpwYXNz", "Basic [REDACTED]"},
		{"basic as an ordinary word", "basic connectivity test passed", "basic connectivity test passed"},

		// Token and key shapes.
		{"jwt", "session " + jwt, "session [REDACTED]"},
		{"aws access key id", "key AKIAIOSFODNN7EXAMPLE used", "key [REDACTED] used"},
		{"aws temporary key id", "ASIAIOSFODNN7EXAMPLE", "[REDACTED]"},
		{"github token", "ghp_" + strings.Repeat("a", 36), "[REDACTED]"},
		{"github fine-grained token", "github_pat_" + strings.Repeat("B", 30), "[REDACTED]"},
		{"gitlab token", "glpat-" + strings.Repeat("x", 20), "[REDACTED]"},
		{"licence key", "activated MSN1.eyJwIjoxfQ.c2ln ok", "activated [REDACTED] ok"},
		{"argon2 hash", "stored $argon2id$v=19$m=65536,t=3,p=4$c2FsdA$aGFzaA done", "stored [REDACTED] done"},
		{"bcrypt hash", `"$2b$10$abcdefghijklmnopqrstuv"`, `"[REDACTED]"`},
		{
			"rsa private key",
			"key:\n" + pem("RSA ", "MIIEow\nIBAAK==") + "\ndone",
			"key:\n[REDACTED]\ndone",
		},
		{
			"ec private key",
			pem("EC ", "MHcCAQ-EEI"),
			"[REDACTED]",
		},
		{
			"openssh private key",
			pem("OPENSSH ", "b3Blbn"),
			"[REDACTED]",
		},
		{"truncated private key", "cert " + strings.SplitAfter(pem("", "MIIEvQIB"), "MIIEvQIB")[0], "cert [REDACTED]"},
		{"certificate is public", "-----BEGIN CERTIFICATE-----", "-----BEGIN CERTIFICATE-----"},

		// Personal data.
		{"ssn", "ssn 123-45-6789 on file", "ssn [REDACTED] on file"},
		{"email", "email=test@example.com", "email=[REDACTED]"},
		{"email in text", "sent to a.b+c@mail.example.org today", "sent to [REDACTED] today"},

		// Payment cards: Luhn-valid windows, with timestamps exempt.
		{"visa contiguous", "card 4111111111111111 declined", "card [REDACTED] declined"},
		{"visa spaced", "card 4111 1111 1111 1111 declined", "card [REDACTED] declined"},
		{"mastercard dashed", "pan=5555-5555-5555-4444", "pan=[REDACTED]"},
		{"amex 15 digits", "amex 378282246310005", "amex [REDACTED]"},
		{"visa 13 digits", "old 4222222222222", "old [REDACTED]"},
		{"discover 19 digits", "pan 6011000000000000001", "pan [REDACTED]"},
		{"epoch-shaped prefix does not hide a card", "1378282246310005", "[REDACTED]"},
		{"leading 1 and zeros do not hide a card", "1004111111111111111", "[REDACTED]"},
		{"year prefix does not hide a card", "2026 4111 1111 1111 1111", "[REDACTED]"},
		{"tab separated", "pan 4111\t1111\t1111\t1111 x", "pan [REDACTED] x"},
		{"adjacent digits before", "id 94111111111111111", "id [REDACTED]"},
		{"adjacent digits after", "id 41111111111111119", "id [REDACTED]"},
		{"dash separated amex run", "378282246310005-7", "[REDACTED]"},
		{"instance id luhn invalid", "stem-1764000000001-1", "stem-1764000000001-1"},
		{"uatp 15 digits leading 1", "uatp 100000000000009", "uatp [REDACTED]"},
		{"mir", "pan 2200000000000004", "pan [REDACTED]"},
		{"rupay", "pan 6080000000000000", "pan [REDACTED]"},
		{"maestro", "pan 5018000000000009", "pan [REDACTED]"},
		{"maestro 19 digits", "pan 5018000000000000007", "pan [REDACTED]"},
		{"implausible 13 digit value, luhn valid", "id 5000000000005", "id [REDACTED]"},
		{"epoch seconds", "ts 1764000000", "ts 1764000000"},
		{"unix ms timestamp, luhn valid", "ts 1764000000000 ok", "ts 1764000000000 ok"},
		{"unix us timestamp", "ts 1764000123456100", "ts 1764000123456100"},
		{"unix ns timestamp with a luhn-valid window", "ts 1764000000000000000", "ts [REDACTED]"},
		{"numeric run id, luhn invalid", "run 1234567890123", "run 1234567890123"},
		{"long numeric id, luhn invalid", "job 5000000000000100", "job 5000000000000100"},
		{"iso timestamp", "at 2026-11-27T10:15:30.123456Z", "at 2026-11-27T10:15:30.123456Z"},
		{"short number", "port 8443 count 4111", "port 8443 count 4111"},
		{"dotted", "card 4111.1111.1111.1111 ok", "card [REDACTED] ok"},
		{"slashed", "4111/1111/1111/1111", "[REDACTED]"},
		{"double spaced", "pan 4111  1111  1111  1111", "pan [REDACTED]"},
		{"en dash", "pan 4111\u20131111\u20131111\u20131111", "pan [REDACTED]"},
		{"dotted amex", "378.2822.46310005", "378.2822.46310005"},
		{"dotted amex 4-6-5", "3782.822463.10005", "[REDACTED]"},
		{"dotted 19 digits", "6011.0000.0000.0000.001", "[REDACTED]"},
		{"dotted card beside a number", "id 7 4111.1111.1111.1111", "id 7 [REDACTED]"},
		{"dotted luhn invalid", "4111.1111.1111.1112", "4111.1111.1111.1112"},
		{"mixed separators", "4111.1111-1111/1111", "4111.1111-1111/1111"},
		{"card beside letters", "pan4111111111111111 card=4111111111111111x", "pan[REDACTED] card=[REDACTED]x"},
		{"card in fewer hex digits than an identifier has", "abcd4111111111111111abcd", "abcd[REDACTED]abcd"},
		{"card in more hex digits than an identifier has", "4111111111111111deadbeefdeadbeefd", "[REDACTED]deadbeefdeadbeefd"},
		{"dashed card in what is no UUID", "a1b2c3d4-4111-1111-1111-1111deadbeef", "a1b2c3d[REDACTED]deadbeef"},
		{"32 digits are no identifier", "41111111111111114111111111111111", "[REDACTED]"},
		{"card in a run as long as an identifier stays", "deadbeef4111111111111111cafebabe", "deadbeef4111111111111111cafebabe"},
		{"card after an identifier", "c02ee4111111111111111df07abbc00a 4111 1111 1111 1111", "c02ee4111111111111111df07abbc00a [REDACTED]"},
		{"identifiers next to other names", "run-c02ee4111111111111111df07abbc00a_1 {C02EE411-1111-4111-9111-11DF07ABBC00}", "run-c02ee4111111111111111df07abbc00a_1 {C02EE411-1111-4111-9111-11DF07ABBC00}"},
		{"oid", "oid 1.3.6.1.4.1.67249.1.2.3.4.5.6.7.8", "oid 1.3.6.1.4.1.67249.1.2.3.4.5.6.7.8"},
		{"ip addresses", "peers 10.0.0.1 10.0.0.2 192.168.100.200", "peers 10.0.0.1 10.0.0.2 192.168.100.200"},
		{"date and time", "at 2026/12/08 19:07:01.123", "at 2026/12/08 19:07:01.123"},

		// URL credentials.
		{"url password", "dial postgres://admin:s3cret@db:5432/x failed", "dial postgres://[REDACTED]@db:5432/x failed"},
		{"url password, no user", "https://:tok@host/", "https://[REDACTED]@host/"},
		{"url password with @", "ftp://u:p@ss@word@host/f", "ftp://[REDACTED]@host/f"},
		{"url password with :", "ssh://u:a:b:c@host", "ssh://[REDACTED]@host"},
		{"url password percent-encoded", "https://u:p%40ss@host?x=1", "https://[REDACTED]@host?x=1"},
		{"url without a password", "https://user@host/path", "https://[REDACTED]@host/path"},

		// Left alone.
		{"empty", "", ""},
		{"plain text", "user logged in successfully", "user logged in successfully"},
		{"username", "username=admin", "username=admin"},
		{"status", "status=active", "status=active"},
		{"address", `msg="listening" addr=0.0.0.0:8445`, `msg="listening" addr=0.0.0.0:8445`},
		{"password hash", "password_hash=argon2id", "password_hash=[REDACTED]"},
		{"user before a password", "user=bob,password=x", "user=bob,password=[REDACTED]"},
		{"prose stays in ordinary messages", "token refresh failed", "token refresh failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := redact.String(tt.in)
			if got != tt.want {
				t.Errorf("String(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
			if again := redact.String(got); again != got {
				t.Errorf("String is not idempotent on %q: %q", got, again)
			}
		})
	}
}

// Cause adds a credential named in prose, which error text carries.
func TestCause(t *testing.T) {
	tests := []struct{ in, want string }{
		{"agent refused password hunter2", "agent refused password [REDACTED]"},
		{"community public refused", "community [REDACTED] refused"},
		{"api-key abc123, retry", "api-key [REDACTED], retry"},
		{"login password: hunter2", "login password: [REDACTED]"},
		{"Bearer abc failed", "Bearer [REDACTED] failed"},
		{"disk on fire", "disk on fire"},
	}
	for _, tt := range tests {
		got := redact.Cause(tt.in)
		if got != tt.want {
			t.Errorf("Cause(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if again := redact.Cause(got); again != got {
			t.Errorf("Cause is not idempotent on %q: %q", got, again)
		}
	}
}

func TestHeaders(t *testing.T) {
	sensitive := []string{
		"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "X-Api-Key", "Api-Key", "Apikey",
		"X-Auth-Token", "X-Access-Token", "X-Refresh-Token", "X-Session-Token", "X-Oauth-Token",
		"X-CSRF-Token", "X-XSRF-Token", "X-Client-Id", "X-Client-Secret",
		"X-Forwarded-For", "X-Real-IP", "X-Client-IP", "X-Cluster-Client-IP", "CF-Connecting-IP",
		"True-Client-IP", "Forwarded",
	}
	sensitive = append(sensitive, "X-Api-Token", "X-Auth-Secret", "X-Session-Id")
	for _, name := range sensitive {
		got := redact.Headers(http.Header{name: {"secret-value"}})
		if got[name] != redact.Placeholder {
			t.Errorf("Headers()[%q] = %q, want the placeholder", name, got[name])
		}
	}

	got := redact.Headers(http.Header{
		"Content-Type":    {"application/json"},
		"Accept":          {"*/*", "text/plain"},
		"X-Custom-Header": {"not-secret"},
		"X-Debug":         {"password=leak"},
	})
	want := map[string]string{
		"Content-Type":    "application/json",
		"Accept":          "*/*, text/plain",
		"X-Custom-Header": "not-secret",
		"X-Debug":         "password=[REDACTED]",
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("Headers()[%q] = %q, want %q", name, got[name], value)
		}
	}
	if len(redact.Headers(http.Header{})) != 0 {
		t.Error("Headers of no headers is not empty")
	}
}

func TestKey(t *testing.T) {
	sensitive := []string{
		"password", "Password", "PASSWORD", "passwd", "pwd", "passphrase", "secret", "token",
		"api_key", "API_KEY", "apikey", "api-key", "access_key", "auth", "authorization", "bearer",
		"credential", "credentials", "private_key", "privatekey", "jwt", "session", "cookie",
		"community", "user_password", "password_hash", "auth_token", "api_key_value", "my_apikey_value",
		"session_id", "session_token", "jwt_secret", "db_password", "user_token", "oauth_token",
		"bearer_token", "snmp.community", "pin", "user_pin", "X-Api-Token", "apiKey", "APIKey", "authToken",
		"csrftoken", "access-key", "otp", "tokenCount",
		"passwords", "dbPasswordHash", "secretsFile", "x_api_tokens", "tokens", "secrets", "sessionid",
		"dbpwd", "userPwd", "userPin", "pins", "awsAccessKeyId", "tokens_total", "Cookies",
		"licenseKey", "X-Pan-Key", "ssh_key", "signingKey",
	}
	for _, key := range sensitive {
		if !redact.Key(key) {
			t.Errorf("Key(%q) = false, want true", key)
		}
	}
	for _, key := range []string{
		"username", "email", "id", "name", "count", "status", "path", "method", "duration",
		"timestamp", "key", "defKey", "ping", "spinner", "author", "scenario", "keyboard",
		"oauth_provider", "hotp_window", "pinned", "clientName", "client_id",
		"auth_protocol", "authProtocol", "password_env",
	} {
		if redact.Key(key) {
			t.Errorf("Key(%q) = true, want false", key)
		}
	}
}

func TestMap(t *testing.T) {
	const removed = "removed-value"
	in := map[string]any{
		"username": "admin",
		"password": removed,
		"token":    removed,
		"api_key":  removed,
		"error":    "login failed with password=secret",
		"email":    "john@example.com",
		"count":    42,
		"enabled":  true,
		"data":     []int{1, 2, 3},
	}
	got := redact.Map(in)
	want := map[string]any{
		"username": "admin",
		"password": redact.Placeholder,
		"token":    redact.Placeholder,
		"api_key":  redact.Placeholder,
		"error":    "login failed with password=[REDACTED]",
		"email":    redact.Placeholder,
		"count":    42,
		"enabled":  true,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("Map()[%q] = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got["data"].([]int); !ok {
		t.Errorf("Map()[data] = %T, want []int", got["data"])
	}
	if in["password"] != removed {
		t.Error("Map changed its input")
	}
	if len(redact.Map(map[string]any{})) != 0 {
		t.Error("Map of an empty map is not empty")
	}
}

func TestMapRecurses(t *testing.T) {
	const removed = "removed-value"
	got := redact.Map(map[string]any{
		"outer": map[string]any{
			"password": removed,
			"list":     []any{"token=" + removed, map[string]string{"secret": removed, "ok": "fine"}},
			"names":    []string{"Bearer " + removed},
		},
	})
	out := fmt.Sprint(got)
	if strings.Contains(out, removed) {
		t.Errorf("Map leaks a nested secret: %v", out)
	}
	if !strings.Contains(out, "fine") {
		t.Errorf("Map dropped a nested value: %v", out)
	}
}

func TestMapBoundsDepth(t *testing.T) {
	deep := map[string]any{"leaf": "x"}
	for range 40 {
		deep = map[string]any{"n": deep}
	}
	if !strings.Contains(fmt.Sprint(redact.Map(deep)), redact.Placeholder) {
		t.Error("Map walked past its depth bound without replacing the rest")
	}
}

// Ordinary error text must survive: a file or host name before a colon is not
// a credential name.
func TestStringKeepsOrdinaryErrors(t *testing.T) {
	for _, in := range []string{
		"open /var/lib/seed/credentials.enc: permission denied",
		"dial tcp auth.example.com:8443: connection refused",
		"load the API token file /etc/niac/tokens.json: open /etc/niac/tokens.json: no such file or directory",
		`open C:\ProgramData\stem\secrets.db: access denied`,
		"open credentials.enc: permission denied",
		"persist sessions: disk full",
		"session: not found",
	} {
		if got := redact.String(in); got != in {
			t.Errorf("String(%q) = %q, want it unchanged", in, got)
		}
	}
	for _, in := range []string{
		"open /var/lib/seed/credentials.enc: permission denied",
		"dial tcp auth.example.com:8443: connection refused",
	} {
		if got := redact.Cause(in); got != in {
			t.Errorf("Cause(%q) = %q, want it unchanged", in, got)
		}
	}
}
