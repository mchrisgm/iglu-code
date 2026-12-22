package datasources

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// AWSKeys is a long-term AWS (or S3-compatible) access key.
type AWSKeys struct {
	AccessKeyID     string
	SecretAccessKey string
}

// Temporary is what STS AssumeRole hands back.
type Temporary struct {
	AccessKeyID, SecretAccessKey, SessionToken string
	Expires                                    time.Time
}

// RoleAssumer gets temporary credentials for a role. STS is the real one;
// mock mode uses a fake (spec §30).
type RoleAssumer interface {
	AssumeRole(ctx context.Context, src Source, caller AWSKeys, sessionName, mode string) (Temporary, error)
}

// STS calls the AWS STS AssumeRole Query API (Version 2011-06-15), signed
// with Signature Version 4. A source with an endpoint (MinIO and other
// S3-compatible stores) is asked at that endpoint, which serves STS too.
type STS struct {
	Client *http.Client
	Now    func() time.Time
}

// stsSeconds is how long the temporary credentials last: the API's default,
// within every role's maximum session.
const stsSeconds = 3600

func (s STS) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// AssumeRole implements RoleAssumer. Unless mode is read_write, the session
// gets a policy that only reads: a session policy can narrow the role's
// rights, never add to them.
func (s STS) AssumeRole(ctx context.Context, src Source, caller AWSKeys, sessionName, mode string) (Temporary, error) {
	region := src.Config.Region
	endpoint := src.Config.Endpoint
	switch {
	case endpoint != "":
	case region == "":
		endpoint = "https://sts.amazonaws.com"
	default:
		endpoint = "https://sts." + region + ".amazonaws.com"
	}
	region = signingRegion(region)
	form := url.Values{"Action": {"AssumeRole"}, "Version": {"2011-06-15"}, "RoleArn": {src.Config.RoleARN},
		"RoleSessionName": {SessionName(sessionName)}, "DurationSeconds": {fmt.Sprint(stsSeconds)}}
	if mode != "read_write" {
		form.Set("Policy", readPolicy(src.Config.Bucket, src.Config.Prefix))
	}
	body := form.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(endpoint, "/")+"/", strings.NewReader(body))
	if err != nil {
		return Temporary{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	signV4(req, []byte(body), caller, region, "sts", s.now())
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second, Transport: metrics.Transport{System: metrics.To(metrics.STS)}}
	}
	res, err := client.Do(req)
	if err != nil {
		return Temporary{}, fmt.Errorf("sts: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var got struct {
		Credentials struct {
			AccessKeyID     string    `xml:"AccessKeyId"`
			SecretAccessKey string    `xml:"SecretAccessKey"`
			SessionToken    string    `xml:"SessionToken"`
			Expiration      time.Time `xml:"Expiration"`
		} `xml:"AssumeRoleResult>Credentials"`
		Code string `xml:"Error>Code"`
	}
	err = xml.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&got)
	if res.StatusCode != http.StatusOK || err != nil || got.Credentials.AccessKeyID == "" {
		// Only AWS's error code: the message can name the account and role.
		return Temporary{}, fmt.Errorf("sts: AssumeRole refused: status %d, code %q", res.StatusCode, got.Code)
	}
	c := got.Credentials
	return Temporary{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, SessionToken: c.SessionToken, Expires: c.Expiration}, nil
}

// readPolicy lets a session list the bucket and read the objects under
// prefix. Listing is not held to the prefix: Test connection's HEAD bucket
// names none. Bucket and prefix hold no quotes or wildcards (config.go).
func readPolicy(bucket, prefix string) string {
	objects := "arn:aws:s3:::" + bucket + "/*"
	if p := strings.Trim(prefix, "/"); p != "" {
		objects = "arn:aws:s3:::" + bucket + "/" + p + "/*"
	}
	return `{"Version":"2012-10-17","Statement":[` +
		`{"Effect":"Allow","Action":["s3:ListBucket","s3:GetBucketLocation"],"Resource":["arn:aws:s3:::` + bucket + `"]},` +
		`{"Effect":"Allow","Action":["s3:GetObject","s3:GetObjectVersion"],"Resource":["` + objects + `"]}]}`
}

var notInSessionName = regexp.MustCompile(`[^\w+=,.@-]`)

// SessionName makes a RoleSessionName from the person's UPN: AWS allows 2
// to 64 of letters, digits and _+=,.@- (STS API reference).
func SessionName(upn string) string {
	s := notInSessionName.ReplaceAllString(upn, "-")
	if len(s) > 64 {
		s = s[:64]
	}
	for len(s) < 2 {
		s += "-"
	}
	return s
}

// signV4 adds Signature Version 4 headers to req, signing its host, its
// x-amz-date and its content type (AWS General Reference, "Create a signed
// AWS API request").
func signV4(req *http.Request, body []byte, keys AWSKeys, region, service string, t time.Time) {
	stamp := t.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	req.Header.Set("X-Amz-Date", stamp)
	headers := map[string]string{"host": req.URL.Host, "x-amz-date": stamp}
	if ct := req.Header.Get("Content-Type"); ct != "" {
		headers["content-type"] = ct
	}
	names := make([]string, 0, len(headers))
	for n := range headers {
		names = append(names, n)
	}
	sort.Strings(names)
	var canonHeaders strings.Builder
	for _, n := range names {
		canonHeaders.WriteString(n + ":" + strings.TrimSpace(headers[n]) + "\n")
	}
	signed := strings.Join(names, ";")
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := strings.Join([]string{req.Method, path, canonicalQuery(req.URL.Query()), canonHeaders.String(), signed, hexHash(body)}, "\n")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hexHash([]byte(canonical))
	key := mac([]byte("AWS4"+keys.SecretAccessKey), day)
	for _, part := range []string{region, service, "aws4_request"} {
		key = mac(key, part)
	}
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+keys.AccessKeyID+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(mac(key, toSign)))
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, awsEscape(k)+"="+awsEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

func awsEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func hexHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}
