$ErrorActionPreference = 'Continue'
$lab = "$HOME\lab"; New-Item -ItemType Directory -Force $lab, C:\labcreds | Out-Null
function Part($name, $block) { "::group::$name"; try { & $block 2>&1 | Out-String -Width 300 } catch { "FAILED: $_" }; '::endgroup::' }

Part 'NuGet reads a link' {
  $dir = "${env:ProgramFiles(x86)}\NuGet\Config"; New-Item -ItemType Directory -Force $dir | Out-Null
  Set-Content C:\labcreds\nuget '<configuration><packageSources><clear/><add key="firm" value="https://nuget.firm.example/v3/index.json"/></packageSources></configuration>'
  New-Item -ItemType SymbolicLink -Path "$dir\NuGet.Config" -Target C:\labcreds\nuget -Force | Out-Null
  Get-ChildItem $dir
  dotnet nuget list source
}
Part 'Maven' {
  mvn --version
  Set-Content C:\labcreds\maven '<settings><mirrors><mirror><id>iglu-x</id><mirrorOf>*</mirrorOf><url>http://127.0.0.1:9000/maven</url></mirror></mirrors></settings>'
  $env:MAVEN_ARGS = '-gs C:\labcreds\maven'
  New-Item -ItemType Directory -Force $lab\mvn | Out-Null; Set-Location $lab\mvn
  Set-Content pom.xml '<project xmlns="http://maven.apache.org/POM/4.0.0"><modelVersion>4.0.0</modelVersion><groupId>a</groupId><artifactId>b</artifactId><version>1</version></project>'
  mvn -B -X package | Select-String 'settings|127.0.0.1' | Select-Object -First 12
}
Part 'Gradle' {
  gradle --version
  New-Item -ItemType Directory -Force $HOME\.gradle\init.d, $lab\gradle | Out-Null; Set-Location $lab\gradle
  Set-Content C:\labcreds\gradle "username=u`npassword=p"
  Set-Content $HOME\.gradle\init.d\iglu.init.gradle "println 'the init script runs, readable: ' + new File('C:/labcreds/gradle').canRead()"
  Set-Content settings.gradle ''; gradle -q help | Select-Object -First 5
}
$server = @'
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        with open(r'C:\labcreds\log.txt', 'a') as f: f.write('%s %s auth=%s\n' % (self.command, self.path, self.headers.get('Authorization')))
        if not self.headers.get('Authorization'):
            self.send_response(401); self.send_header('WWW-Authenticate', 'Basic realm="x"'); self.end_headers(); return
        if self.path.endswith('config.json'):
            self.send_response(200); self.end_headers(); self.wfile.write(b'{"dl":"http://127.0.0.1:9000/dl","auth-required":true}'); return
        self.send_response(404); self.end_headers()
    do_HEAD = do_GET
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(('127.0.0.1', 9000), H).serve_forever()
'@
Set-Content C:\labcreds\server.py $server
$p = Start-Process python -ArgumentList 'C:\labcreds\server.py' -PassThru -WindowStyle Hidden
Start-Sleep 3
Part 'cargo' {
  cargo --version
  New-Item -ItemType Directory -Force C:\Users\.cargo, $lab\cargo\src | Out-Null; Set-Location $lab\cargo
  Set-Content -NoNewline C:\labcreds\cargo 'Basic dTpw'
  Set-Content C:\Users\.cargo\config.toml "[source.crates-io]`nreplace-with = ""iglu""`n`n[registries.iglu]`nindex = ""sparse+http://127.0.0.1:9000/cargo/""`ncredential-provider = ""cargo:token-from-stdout cmd /c type C:\\labcreds\\cargo""`n"
  Get-Content C:\Users\.cargo\config.toml
  Set-Content Cargo.toml "[package]`nname = ""x""`nversion = ""0.1.0""`nedition = ""2021""`n[dependencies]`nserde = ""1"""
  Set-Content src\lib.rs ''
  cargo fetch
}
Part 'netrc' {
  Set-Content C:\labcreds\netrc 'machine 127.0.0.1 login u password p'
  $env:NETRC = 'C:\labcreds\netrc'
  python -m pip download --no-deps -i http://127.0.0.1:9000/simple nothing-here -d $lab
  $env:GOPROXY = 'http://127.0.0.1:9000/go'; $env:GONOSUMDB = '*'; $env:GOFLAGS = '-mod=mod'
  New-Item -ItemType Directory -Force $lab\go | Out-Null; Set-Location $lab\go; go mod init x; go get firm.example/x@v1.0.0
}
Part 'npm' {
  Set-Content C:\labcreds\npmrc '//127.0.0.1:9000/npm/:_auth=dTpw'
  Set-Content C:\labcreds\global 'registry=http://127.0.0.1:9000/npm/'
  $env:NPM_CONFIG_USERCONFIG = 'C:\labcreds\npmrc'; $env:NPM_CONFIG_GLOBALCONFIG = 'C:\labcreds\global'
  Set-Location $lab; npm view nothing-here
}
Part 'what the server saw' { Get-Content C:\labcreds\log.txt }
Stop-Process -Id $p.Id
Part 'R' {
  Get-ChildItem 'C:\Program Files\R' -ErrorAction SilentlyContinue
  $r = Get-ChildItem 'C:\Program Files\R\*\bin\Rscript.exe' | Select-Object -First 1
  Set-Content C:\labcreds\Rprofile.site 'local(options(repos = c(CRAN = "https://cran.firm.example")))'
  $env:R_PROFILE = 'C:/labcreds/Rprofile.site'
  if ($r) { & $r -e "print(getOption('repos')); print(path.expand('~')); print(Sys.getenv('HOME'))" }
}
Part 'go env file' { go env GOENV }
