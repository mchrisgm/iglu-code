package datasources

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

// AWS's Signature Version 4 test suite, case get-vanilla.
func TestSignV4MatchesAWSsTestSuite(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://example.amazonaws.com/", nil)
	at, _ := time.Parse("20060102T150405Z", "20150830T123600Z")
	//nolint:gosec // G101: AWS's published test-suite key
	signV4(req, nil, AWSKeys{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}, "us-east-1", "service", at)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Errorf("Authorization =\n%s\nwant\n%s", got, want)
	}
}

func TestSessionNameKeepsWhatAWSAllows(t *testing.T) {
	for in, want := range map[string]string{
		"maya.lee@firm.example": "maya.lee@firm.example",
		"o'brien x@firm":        "o-brien-x@firm",
		"a":                     "a-",
		strings.Repeat("z", 70): strings.Repeat("z", 64),
	} {
		if got := SessionName(in); got != want {
			t.Errorf("SessionName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAssumeRoleAsksTheSourcesEndpointAndReadsTheCredentials(t *testing.T) {
	var form, auth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form, auth = r.PostForm.Encode(), r.Header.Get("Authorization")
		if r.PostForm.Get("RoleArn") == "arn:aws:iam::1:role/denied" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<ErrorResponse><Error><Code>AccessDenied</Code><Message>User arn:aws:iam::1:user/x is not authorized</Message></Error></ErrorResponse>`))
			return
		}
		_, _ = w.Write([]byte(`<AssumeRoleResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleResult><Credentials>
<AccessKeyId>ASIATEMP</AccessKeyId><SecretAccessKey>tempsecret</SecretAccessKey><SessionToken>tok</SessionToken><Expiration>2026-12-21T05:00:00Z</Expiration>
</Credentials></AssumeRoleResult></AssumeRoleResponse>`))
	}))
	defer srv.Close()
	s := STS{Client: srv.Client()}
	src := Source{Config: Config{Endpoint: srv.URL, RoleARN: "arn:aws:iam::1:role/research-read"}}
	got, err := s.AssumeRole(context.Background(), src, AWSKeys{AccessKeyID: "AKIAIGLU", SecretAccessKey: "s"}, "maya@firm.example", "read_write")
	if err != nil || got.AccessKeyID != "ASIATEMP" || got.SessionToken != "tok" || got.Expires.IsZero() {
		t.Fatalf("AssumeRole = %+v, %v", got, err)
	}
	for _, want := range []string{"Action=AssumeRole", "Version=2011-06-15", "RoleSessionName=maya%40firm.example", "DurationSeconds=3600"} {
		if !strings.Contains(form, want) {
			t.Errorf("request %q lacks %q", form, want)
		}
	}
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIAIGLU/") || !strings.Contains(auth, "/us-east-1/sts/aws4_request") {
		t.Errorf("Authorization = %q", auth)
	}
	if strings.Contains(form, "Policy=") {
		t.Errorf("read_write request %q narrows the role", form)
	}
	// Read mode narrows the role to reading the source's bucket and prefix,
	// whatever the role itself may do (spec §8.6).
	src.Config.Bucket, src.Config.Prefix = "research", "curated/2026"
	if _, err := s.AssumeRole(context.Background(), src, AWSKeys{AccessKeyID: "A", SecretAccessKey: "s"}, "maya", "read"); err != nil {
		t.Fatal(err)
	}
	values, err := url.ParseQuery(form)
	want := `{"Version":"2012-10-17","Statement":[` +
		`{"Effect":"Allow","Action":["s3:ListBucket","s3:GetBucketLocation"],"Resource":["arn:aws:s3:::research"]},` +
		`{"Effect":"Allow","Action":["s3:GetObject","s3:GetObjectVersion"],"Resource":["arn:aws:s3:::research/curated/2026/*"]}]}`
	if got := values.Get("Policy"); err != nil || got != want {
		t.Errorf("read policy = %s, %v\nwant %s", got, err, want)
	}
	src.Config.RoleARN = "arn:aws:iam::1:role/denied"
	if _, err := s.AssumeRole(context.Background(), src, AWSKeys{AccessKeyID: "A", SecretAccessKey: "s"}, "maya", "read"); err == nil || !strings.Contains(err.Error(), "AccessDenied") || strings.Contains(err.Error(), "arn:") {
		t.Errorf("refused AssumeRole = %v; want the code only", err)
	}
}

// The broker's STS call is held to the data networks like any other dial to a
// source, and follows no redirect (spec §8.4).
func TestSTSCallsStayInsideTheDataNetworks(t *testing.T) {
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	src := Source{Config: Config{Endpoint: srv.URL, RoleARN: "arn:aws:iam::1:role/r", Bucket: "b"}}
	for network, want := range map[string]int{"10.0.0.0/8": 0, "127.0.0.0/8": 1} {
		calls = 0
		cat := &Catalog{Allowed: func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix(network)} }}
		s := STS{Client: cat.Prober(roots).HTTPClient(Target{})}
		if _, err := s.AssumeRole(context.Background(), src, AWSKeys{AccessKeyID: "A", SecretAccessKey: "s"}, "maya", "read"); err == nil || calls != want {
			t.Errorf("allowed %s: %d calls (want %d), err %v", network, calls, want, err)
		}
	}
}
