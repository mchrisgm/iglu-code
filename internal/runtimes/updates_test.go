package runtimes

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// indexes answers each index address with a trimmed copy of the real
// upstream document (December 2026), and 404 otherwise.
type indexes map[string]string

func (ix indexes) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := ix[req.URL.String()]
	status := http.StatusOK
	if !ok {
		status, body = http.StatusNotFound, "not found"
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

var sum = func(c string) string { return strings.Repeat(c, 64) }

const dotnet11 = "https://builds.dotnet.microsoft.com/dotnet/release-metadata/11.0/releases.json"
const dotnet10 = "https://builds.dotnet.microsoft.com/dotnet/release-metadata/10.0/releases.json"

var upstream = indexes{
	nodeIndex: `[{"version":"v27.0.0-alpha.0.4.0"},{"version":"v26.15.1"},{"version":"v26.15.0"},{"version":"v24.24.0"},{"version":"v23.11.1"},{"version":"v22.24.0"},{"version":"v20.20.0"}]`,
	nodeSchedule: `{"v20":{"start":"2023-04-18","end":"2026-04-30"},"v22":{"end":"2027-04-30"},"v23":{"end":"2025-06-01"},
		"v24":{"end":"2028-04-30"},"v26":{"end":"2029-04-30"},"v27":{"end":"2027-06-01"}}`,
	"https://nodejs.org/dist/v26.15.1/SHASUMS256.txt": sum("a") + "  node-v26.15.1-linux-x64.tar.xz\n" + sum("f") + "  node-v26.15.1-win-x64.zip\n",
	"https://nodejs.org/dist/v24.24.0/SHASUMS256.txt": sum("b") + "  node-v24.24.0-linux-x64.tar.xz\n" + sum("e") + "  node-v24.24.0-win-x64.zip\n",
	"https://nodejs.org/dist/v22.24.0/SHASUMS256.txt": sum("c") + "  node-v22.24.0-linux-x64.tar.xz\n" + sum("d") + "  node-v22.24.0-win-x64.zip\n",
	pythonLatest: `{"version":1,"tag":"20261215","release_url":"https://github.com/astral-sh/python-build-standalone/releases/tag/20261215",
		"asset_url_prefix":"https://github.com/astral-sh/python-build-standalone/releases/download/20261215"}`,
	pythonCycle: `{"3.16":{"status":"feature","end_of_life":"2032-10"},"3.14":{"status":"bugfix","end_of_life":"2030-10"},
		"3.13":{"status":"bugfix","end_of_life":"2029-10"},"3.9":{"status":"end-of-life","end_of_life":"2025-10"}}`,
	"https://github.com/astral-sh/python-build-standalone/releases/download/20261215/SHA256SUMS": sum("1") + "  cpython-3.14.11+20261215-x86_64-unknown-linux-gnu-install_only.tar.gz\n" +
		sum("2") + "  cpython-3.14.11+20261215-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz\n" +
		sum("3") + "  cpython-3.14.11+20261215-aarch64-unknown-linux-gnu-install_only.tar.gz\n" +
		sum("8") + "  cpython-3.14.11+20261215-x86_64-pc-windows-msvc-install_only.tar.gz\n" +
		sum("4") + "  cpython-3.13.18+20261215-x86_64-unknown-linux-gnu-install_only.tar.gz\n" +
		sum("5") + "  cpython-3.16.0a2+20261215-x86_64-unknown-linux-gnu-install_only.tar.gz\n" +
		sum("6") + "  cpython-3.9.25+20261215-x86_64-unknown-linux-gnu-install_only.tar.gz\n",
	goIndex: `[{"version":"go1.27.5","stable":true,"files":[{"filename":"go1.27.5.linux-amd64.tar.gz","os":"linux","arch":"amd64","kind":"archive","sha256":"` + sum("7") + `"},
		{"filename":"go1.27.5.windows-amd64.msi","os":"windows","arch":"amd64","kind":"installer","sha256":"` + sum("4") + `"},
		{"filename":"go1.27.5.windows-amd64.zip","os":"windows","arch":"amd64","kind":"archive","sha256":"` + sum("5") + `"},
		{"filename":"go1.27.5.src.tar.gz","os":"","arch":"","kind":"source","sha256":"` + sum("8") + `"}]},
		{"version":"go1.26.12","stable":true,"files":[{"filename":"go1.26.12.linux-amd64.tar.gz","os":"linux","arch":"amd64","kind":"archive","sha256":"` + sum("9") + `"}]}]`,
	adoptiumIndex: `{"available_lts_releases":[21,25],"most_recent_feature_release":27}`,
	"https://api.adoptium.net/v3/assets/latest/21/hotspot?architecture=x64&image_type=jdk&os=linux&vendor=eclipse": `[{"release_name":"jdk-21.0.13.1+2","release_link":"https://github.com/adoptium/temurin21-binaries/releases/tag/jdk-21.0.13.1%2B2",
		"binary":{"package":{"link":"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_linux_hotspot_21.0.13.1_2.tar.gz",
		"checksum":"BB8A93F9AE6E7A693B2B721E85DBEFF26AE1A77447985A8D7AFCDD9C7CF6222E","signature_link":"https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13.1%2B2/OpenJDK21U-jdk_x64_linux_hotspot_21.0.13.1_2.tar.gz.sig"}}}]`,
	"https://api.adoptium.net/v3/assets/latest/25/hotspot?architecture=x64&image_type=jdk&os=linux&vendor=eclipse":   `[]`,
	"https://api.adoptium.net/v3/assets/latest/27/hotspot?architecture=x64&image_type=jdk&os=linux&vendor=eclipse":   `[{"release_name":"jdk-27.0.1.1+4","binary":{"package":{"link":"https://github.com/x.tar.gz","checksum":"` + sum("d") + `","signature_link":"https://github.com/x.tar.gz.sig"}}}]`,
	"https://api.adoptium.net/v3/assets/latest/21/hotspot?architecture=x64&image_type=jdk&os=windows&vendor=eclipse": `[{"release_name":"jdk-21.0.13.1+2","binary":{"package":{"link":"https://github.com/w.zip","checksum":"` + sum("9") + `","signature_link":"https://github.com/w.zip.sig"}}}]`,
	"https://api.adoptium.net/v3/assets/latest/25/hotspot?architecture=x64&image_type=jdk&os=windows&vendor=eclipse": `[]`,
	"https://api.adoptium.net/v3/assets/latest/27/hotspot?architecture=x64&image_type=jdk&os=windows&vendor=eclipse": `[]`,
	rustStable: "manifest-version = \"2\"\n[pkg.cargo]\nversion = \"0.101.0 (abc 2026-11-20)\"\n[pkg.rust]\nversion = \"1.100.1 (20ddd0171 2026-11-25)\"\n" +
		"[pkg.rust.target.aarch64-unknown-linux-gnu]\nxz_url = \"https://static.rust-lang.org/dist/2026-11-27/rust-1.100.1-aarch64-unknown-linux-gnu.tar.xz\"\nxz_hash = \"" + sum("e") + "\"\n" +
		"[pkg.rust.target.x86_64-unknown-linux-gnu]\navailable = true\nxz_url = \"https://static.rust-lang.org/dist/2026-11-27/rust-1.100.1-x86_64-unknown-linux-gnu.tar.xz\"\nxz_hash = \"" + sum("0") + "\"\n" +
		"[pkg.rust.target.x86_64-pc-windows-gnu]\nxz_url = \"https://static.rust-lang.org/dist/2026-11-27/rust-1.100.1-x86_64-pc-windows-gnu.tar.xz\"\nxz_hash = \"" + sum("6") + "\"\n",
	dotnetIndex: `{"releases-index":[{"channel-version":"11.0","support-phase":"active","eol-date":"2029-11-13","releases.json":"` + dotnet11 + `"},
		{"channel-version":"10.0","support-phase":"active","eol-date":"2028-11-14","releases.json":"` + dotnet10 + `"},
		{"channel-version":"9.0","support-phase":"maintenance","eol-date":"2026-11-10","releases.json":"https://builds.dotnet.microsoft.com/9.json"},
		{"channel-version":"12.0","support-phase":"preview","eol-date":null,"releases.json":"https://builds.dotnet.microsoft.com/12.json"}]}`,
	dotnet11: `{"releases":[{"release-notes":"https://github.com/dotnet/core/blob/main/release-notes/11.0/11.0.1/11.0.1.md","sdk":{"version":"11.0.101","files":[
		{"name":"dotnet-sdk-linux-arm64.tar.gz","rid":"linux-arm64","url":"https://builds.dotnet.microsoft.com/dotnet/Sdk/11.0.101/dotnet-sdk-11.0.101-linux-arm64.tar.gz","hash":"` + strings.Repeat("a", 128) + `"},
		{"name":"dotnet-sdk-win-x64.exe","rid":"win-x64","url":"https://builds.dotnet.microsoft.com/x.exe","hash":"` + strings.Repeat("e", 128) + `"},
		{"name":"dotnet-sdk-win-x64.zip","rid":"win-x64","url":"https://builds.dotnet.microsoft.com/dotnet/Sdk/11.0.101/dotnet-sdk-11.0.101-win-x64.zip","hash":"` + strings.Repeat("d", 128) + `"},
		{"name":"dotnet-sdk-linux-x64.tar.gz","rid":"linux-x64","url":"https://builds.dotnet.microsoft.com/dotnet/Sdk/11.0.101/dotnet-sdk-11.0.101-linux-x64.tar.gz","hash":"` + strings.Repeat("B", 128) + `"}]}},
		{"sdk":{"version":"11.0.100","files":[]}}]}`,
	dotnet10: `{"releases":[{"release-notes":"https://github.com/dotnet/core/blob/main/release-notes/10.0/10.0.5/10.0.5.md","sdk":{"version":"10.0.405","files":[
		{"name":"dotnet-sdk-linux-x64.zip","rid":"linux-x64","url":"https://builds.dotnet.microsoft.com/x.zip","hash":"` + strings.Repeat("e", 128) + `"},
		{"name":"dotnet-sdk-linux-x64.tar.gz","rid":"linux-x64","url":"https://builds.dotnet.microsoft.com/dotnet/Sdk/10.0.405/dotnet-sdk-10.0.405-linux-x64.tar.gz","hash":"` + strings.Repeat("c", 128) + `"}]}}]}`,
	rVersions: `{"r_versions":["3.6.3","4.4.3","4.5.0","4.5.3","4.6.0","4.6.2","devel","next"]}`,
}

// checksum names an offer's checksum by its first character, 512: for SHA-512.
func checksum(a Available) string {
	switch {
	case a.SHA256 != "":
		return a.SHA256[:1]
	case a.SHA512 != "":
		return "512:" + a.SHA512[:1]
	}
	return "none"
}

func TestCheckForUpdatesReadsTheUpstreamIndexes(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := store.New(pool).UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: "go", Version: "1.26.12"}); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	ix := maps.Clone(upstream)
	s.Client = &http.Client{Transport: ix}
	src := Source{Hosts: []string{"nodejs.org", "raw.githubusercontent.com", "peps.python.org", "go.dev", "api.adoptium.net", "static.rust-lang.org", "github.com",
		"builds.dotnet.microsoft.com", "cdn.posit.co"}}
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

	found, problems, err := s.CheckForUpdates(ctx, src, false, now)
	if err != nil || len(problems) != 0 {
		t.Fatalf("problems %v, %v", problems, err)
	}
	var got []string
	for _, a := range found {
		eol := "-"
		if a.EOL != nil {
			eol = a.EOL.Format(time.DateOnly)
		}
		got = append(got, a.Lang+" "+a.Version+" "+checksum(a)+" "+eol+" "+map[bool]string{true: "signed", false: "unsigned"}[a.SignatureURL != ""])
	}
	want := []string{
		"python 3.14.11 1 2030-10-01 unsigned", "python 3.13.18 4 2029-10-01 unsigned",
		"node 26.15.1 a 2029-04-30 signed", "node 24.24.0 b 2028-04-30 signed", "node 22.24.0 c 2027-04-30 signed",
		"java 27.0.1.1+4 d - signed", "java 21.0.13.1+2 b - signed",
		"go 1.27.5 7 - signed", // 1.26.12 is in the catalogue already
		"r 4.6.2 none - unsigned", "r 4.5.3 none - unsigned",
		"dotnet 11.0.101 512:b 2029-11-13 unsigned", "dotnet 10.0.405 512:c 2028-11-14 unsigned",
		"rust 1.100.1 0 - signed",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, a := range found {
		if a.Lang == "python" && !strings.Contains(a.URL, "cpython-3.14.11%2B20261215-x86_64") && !strings.Contains(a.URL, "cpython-3.13.18%2B20261215-x86_64") {
			t.Errorf("python URL %s", a.URL)
		}
		if a.Lang == "r" && a.URL != "https://cdn.posit.co/r/manylinux_2_34/R-"+a.Version+"-manylinux_2_34.tar.gz" {
			t.Errorf("R URL %s", a.URL)
		}
		if a.Lang == "dotnet" && !strings.HasSuffix(a.URL, "/dotnet-sdk-"+a.Version+"-linux-x64.tar.gz") {
			t.Errorf(".NET URL %s", a.URL)
		}
		if a.Lang == "java" && a.Version == "21.0.13.1+2" && a.SHA256 != strings.ToLower("BB8A93F9AE6E7A693B2B721E85DBEFF26AE1A77447985A8D7AFCDD9C7CF6222E") {
			t.Errorf("java checksum %s", a.SHA256)
		}
	}

	// With Windows templates, its builds too: of a version that igloos have on Linux
	// only as well, and not of one that has it.
	sha := sum("5")
	if _, err := store.New(pool).ImportWindowsRuntime(ctx, store.ImportWindowsRuntimeParams{Lang: "java", Version: "21.0.13.1+2", Sha256: sha}); err != nil {
		t.Fatal(err)
	}
	if err := store.New(pool).UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: "go", Version: "1.27.5", ArtifactRef: sha, Sha256: sha}); err != nil {
		t.Fatal(err)
	}
	both, problems, err := s.CheckForUpdates(ctx, src, true, now)
	if err != nil || len(problems) != 0 {
		t.Fatalf("problems %v, %v", problems, err)
	}
	got = nil
	for _, a := range both {
		if a.Windows {
			got = append(got, a.Lang+" "+a.Version+" "+checksum(a)+" "+a.URL)
		} else if a.Lang == "go" {
			t.Errorf("Go for Linux is offered again: %+v", a)
		}
	}
	want = []string{
		"python 3.14.11 8 https://github.com/astral-sh/python-build-standalone/releases/download/20261215/cpython-3.14.11%2B20261215-x86_64-pc-windows-msvc-install_only.tar.gz",
		"node 26.15.1 f https://nodejs.org/dist/v26.15.1/node-v26.15.1-win-x64.zip", "node 24.24.0 e https://nodejs.org/dist/v24.24.0/node-v24.24.0-win-x64.zip",
		"node 22.24.0 d https://nodejs.org/dist/v22.24.0/node-v22.24.0-win-x64.zip", "go 1.27.5 5 https://go.dev/dl/go1.27.5.windows-amd64.zip",
		"r 4.6.2 none https://cloud.r-project.org/bin/windows/base/old/4.6.2/R-4.6.2-win.exe", "r 4.5.3 none https://cloud.r-project.org/bin/windows/base/old/4.5.3/R-4.5.3-win.exe",
		"dotnet 11.0.101 512:d https://builds.dotnet.microsoft.com/dotnet/Sdk/11.0.101/dotnet-sdk-11.0.101-win-x64.zip",
		"rust 1.100.1 6 https://static.rust-lang.org/dist/2026-11-27/rust-1.100.1-x86_64-pc-windows-gnu.tar.xz",
	}
	if len(both) != len(want)+len(found)-1 || strings.Join(got, "\n") != strings.Join(want, "\n") { // Go for Linux is in the catalogue
		t.Errorf("found %d, with\n%s\nwant\n%s", len(both), strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// One upstream down, or off the host list, leaves the others.
	src.Hosts = []string{"nodejs.org", "raw.githubusercontent.com", "go.dev", "api.adoptium.net", "static.rust-lang.org", "github.com", "builds.dotnet.microsoft.com", "cdn.posit.co"}
	delete(ix, rustStable)
	found, problems, err = s.CheckForUpdates(ctx, src, false, now)
	if err != nil || len(problems) != 2 || problems[0].Lang != "python" || problems[1].Lang != "rust" || len(found) != 9 {
		t.Errorf("found %d, problems %+v, %v", len(found), problems, err)
	}
}

func TestAMirrorStandsInForItsUpstreamHost(t *testing.T) {
	src := Source{Mirrors: []Mirror{{Upstream: "nodejs.org", URL: "https://art.example.com/artifactory/node-dist/"}, {Upstream: "bad.example", URL: "http://art.example.com"}}}
	for in, want := range map[string]string{
		"https://nodejs.org/dist/index.json":       "https://art.example.com/artifactory/node-dist/dist/index.json",
		"https://NodeJS.org/dist/v1/a%2Bb.tgz?x=1": "https://art.example.com/artifactory/node-dist/dist/v1/a%2Bb.tgz?x=1",
		"https://go.dev/dl/?mode=json":             "https://go.dev/dl/?mode=json",
		"https://bad.example/x":                    "refused",
	} {
		u, _ := url.Parse(in)
		got, err := src.route(u)
		if err != nil {
			if want != "refused" {
				t.Errorf("%s: %v", in, err)
			}
			continue
		}
		if got.String() != want {
			t.Errorf("%s routes to %s, want %s", in, got, want)
		}
	}

	// A check for updates reads Node.js through the mirror, with nodejs.org off the host list.
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	ix := indexes{}
	for k, v := range upstream {
		ix[strings.Replace(k, "https://nodejs.org/", "https://art.example.com/artifactory/node-dist/", 1)] = v
	}
	s := New(pool)
	s.Client = &http.Client{Transport: ix}
	src = Source{Hosts: []string{"art.example.com", "raw.githubusercontent.com", "peps.python.org", "go.dev", "api.adoptium.net", "static.rust-lang.org", "github.com",
		"builds.dotnet.microsoft.com", "cdn.posit.co"}, Mirrors: src.Mirrors[:1]}
	found, problems, err := s.CheckForUpdates(ctx, src, false, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC))
	node := 0
	for _, a := range found {
		if a.Lang == "node" {
			node++
		}
	}
	if err != nil || len(problems) != 0 || node != 3 {
		t.Errorf("node offers %d, problems %+v, %v", node, problems, err)
	}
}
