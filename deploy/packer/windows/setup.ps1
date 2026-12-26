# Installs what a Windows igloo has (spec §12.18), as LocalSystem, from the
# folder it is in: the build's CD, or the one that .github/workflows/windows.yml
# makes to try it.
#
# Pinned downloads are checked against the SHA-256 below. To move to a newer
# version, change the version and its hash together.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$build = Get-Content -Raw "$PSScriptRoot\build.json" | ConvertFrom-Json
$programs = 'C:\Program Files\Iglu'     # agentapi.WindowsPrograms
$state = 'C:\ProgramData\Iglu\state'    # agentapi.WindowsState
$work = 'C:\iglu-build'

function Invoke-Program([string]$file, [string[]]$arguments, [int[]]$fine = @(0, 3010)) { # 3010 asks for a restart
    $p = Start-Process -FilePath $file -ArgumentList $arguments -Wait -PassThru
    if ($p.ExitCode -notin $fine) { throw "$file $arguments ended with $($p.ExitCode)" }
}

function Get-Pinned([string]$name, [string]$url, [string]$sha256) {
    $file = "$work\$name"
    curl.exe --fail --silent --show-error --location --retry 3 --retry-all-errors --output $file $url
    if ($LASTEXITCODE) { throw "$url could not be downloaded" }
    if ((Get-FileHash -Algorithm SHA256 $file).Hash -ne $sha256) { throw "$url does not match its pinned SHA-256" }
    Write-Host "installing $name"
    $file
}

function Install-Msi([string]$file, [string[]]$more = @()) {
    Invoke-Program msiexec.exe (@('/i', $file, '/qn', '/norestart') + $more)
}

# For administrators only, because the enrolment key passes through.
New-Item -ItemType Directory -Force $work | Out-Null
Invoke-Program icacls.exe $work, '/inheritance:r', '/grant:r', '*S-1-5-18:(OI)(CI)F', '*S-1-5-32-544:(OI)(CI)F'

Invoke-Program (Get-Pinned git.exe 'https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/Git-2.56.1.2-64-bit.exe' `
        4666C08263A3D9E2B2631CC27A4B4B4FAC67CE9815470B8FE10219DC09BD8B1F) '/SP-', '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART'
Invoke-Program (Get-Pinned vscode.exe 'https://vscode.download.prss.microsoft.com/dbazure/download/stable/5333c1dd678257d8b3d71cbd683e0923ad2d3d0d/VSCodeSetup-x64-1.151.1.exe' `
        1B9D5C767E96A95AC0353B98574635D33C7E90A0323E51BD4F896FA3277AC40B) '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/MERGETASKS=!runcode,addcontextmenufiles,addcontextmenufolders,associatewithfiles,addtopath'

# The ODBC drivers of the data sources (spec §8.2). Microsoft's needs its C++ runtime.
Invoke-Program (Get-Pinned vcredist.exe 'https://download.visualstudio.microsoft.com/download/pr/78d061c5-9ef3-42ab-98ed-3309d1095dc4/9C02C9ED120F671B900E6B9471D890E3B2414117A7E53F4AE2E855466FA2B7C9/VC_redist.x64.exe' `
        9C02C9ED120F671B900E6B9471D890E3B2414117A7E53F4AE2E855466FA2B7C9) '/install', '/quiet', '/norestart' 0, 3010, 1638 # 1638: a newer one is there
Install-Msi (Get-Pinned msodbcsql.msi 'https://download.microsoft.com/download/d624e1c6-293b-4d6f-91b8-6e515a5d6a77/amd64/1033/msodbcsql.msi' `
        21EF69E4B942F18ACED55FA7C3A8D7263004E113A96690BAC7509645E1B1A310) IACCEPTMSODBCSQLLICENSETERMS=YES
Install-Msi (Get-Pinned psqlodbc.msi 'https://github.com/postgresql-interfaces/psqlodbc/releases/download/REL-18_00_0009/psqlodbc_x64.msi' `
        FF2154DB9341BA7F9EACF7DD2818A6ECE03594C0E5DC1B66693B37F685E05597)
Install-Msi (Get-Pinned mariadb-odbc.msi 'https://dlm.mariadb.com/Connectors/odbc/connector-odbc-3.2.8/mariadb-connector-odbc-3.2.8-win64.msi' `
        9466158B35910DE29B58592CC2FA403C37C9E4A1BF39A41B35B1334100C16C79)

# For SQLite files. The author offers no HTTPS, so the hash alone vouches for it.
Invoke-Program (Get-Pinned sqliteodbc.exe 'http://www.ch-werner.de/sqliteodbc/sqliteodbc_w64.exe' `
        A4804E4F54F42C721DF1323C5FCAC101A8C7A577E7F20979227324CEAB572D51) '/S'
if ($build.languages -contains 'oracle') { # its Instant Client
    $oracle = 'C:\Program Files\Oracle'
    $source = 'https://download.oracle.com/otn_software/nt/instantclient/2326400'
    Expand-Archive -Force (Get-Pinned oracle.zip "$source/instantclient-basiclite-windows.x64-23.26.4.0.0.zip" 7586C02A2926F619A0B16A9AE32E85BB3605798AA177155B065FFFB48A1EE0B8) $oracle
    Expand-Archive -Force (Get-Pinned oracle-odbc.zip "$source/instantclient-odbc-windows.x64-23.26.4.0.0.zip" 621ED172606C2C1E6AF9B5D13F0567E536D0960EA47AADBEF8208A0E86D81548) $oracle
    # It names the driver after this folder; the agent has the name too (onWindows).
    $p = Start-Process "$oracle\instantclient_23_26\odbc_install.exe" -WorkingDirectory "$oracle\instantclient_23_26" -Wait -PassThru
    if ($p.ExitCode) { throw "Oracle's odbc_install.exe ended with $($p.ExitCode)" }
}

if ($build.languages -contains 'python') {
    Invoke-Program (Get-Pinned python.exe 'https://www.python.org/ftp/python/3.14.11/python-3.14.11-amd64.exe' `
            6151191BC5710E215E92EDD214056313415330105E563C8028B78054539DABAE) '/quiet', 'InstallAllUsers=1', 'PrependPath=1', 'Include_test=0'
    # What a notebook job runs with (spec §23.1).
    Invoke-Program 'C:\Program Files\Python314\python.exe' '-m', 'pip', 'install', '--disable-pip-version-check', 'papermill==2.7.0', 'ipykernel==7.4.0'
}
if ($build.languages -contains 'r') {
    Invoke-Program (Get-Pinned r.exe 'https://cloud.r-project.org/bin/windows/base/old/4.6.2/R-4.6.2-win.exe' `
            B0B0053BAA1963B6D8A28C9642D50107EF9CE2F41C8B9A90E952846C8918B38A) '/VERYSILENT', '/SUPPRESSMSGBOXES', '/NORESTART'
}

if ($build.languages -contains 'nvidia') {
    # The driver for a graphics card of the igloo's own (spec §12.17), of the branch that
    # gpu-vm has. This machine has no card, which NVIDIA's installer insists on. So the driver
    # waits in Windows' own store, where Windows finds it when an igloo has one. Of the
    # package's lists of cards, this one has the professional ones; each takes 2 GB.
    $server = (Get-CimInstance Win32_OperatingSystem).ProductType -ne 1
    $for, $sha256, $list = if ($server) { 'winserver-2022-2025', 'FB2E707EE445AB31894A958C1FCEA7BB7941CBE22B04F95B710AE51814BCF6C5', 'nv_dispswi.inf' }
    else { 'win10-win11-64bit', '1C5614B38FB015E5C1218DA22C41CAF103800D9C1B963B531DDA5F0E88CE09D8', 'nv_dispwi.inf' }
    $package = Get-Pinned nvidia.exe "https://us.download.nvidia.com/tesla/582.99/582.99-data-center-tesla-desktop-$for-dch-international.exe" $sha256
    $unpack = Get-Pinned 7zr.exe 'https://github.com/ip7z/7zip/releases/download/26.03/7zr.exe' AD4C82FADCBDF93C03B4FC440F300509C7D60C5C2F4D183E35D9D70D6957037D
    Invoke-Program $unpack 'x', '-y', '-bso0', "-o$work\nvidia", $package, 'Display.Driver'
    Invoke-Program pnputil.exe '/add-driver', "$work\nvidia\Display.Driver\$list"
    Remove-Item -Recurse -Force "$work\nvidia", $package
}

# cloudbase-init gives an igloo its name before it first starts, and its address
# when it does, from the drive that Proxmox makes for cloud-init. The copy of an
# igloo has started before, so it gets its name for the next start. It does nothing
# else that such a drive may ask for: the agent does the rest.
# https://cloudbase-init.readthedocs.io/en/latest/config.html
Install-Msi (Get-Pinned cloudbase-init.msi 'https://www.cloudbase.it/downloads/CloudbaseInitSetup_1_1_8_x64.msi' `
        0E7FA42E0CBC0CE7657F85730B0C6CC7AFC4087A3639DF0FF51A721A0BE19BD5) RUN_SERVICE_AS_LOCAL_SYSTEM=1
$cloudbase = 'C:\Program Files\Cloudbase Solutions\Cloudbase-Init'
$common = @"
[DEFAULT]
metadata_services=cloudbaseinit.metadata.services.configdrive.ConfigDriveService
allow_reboot=false
stop_service_on_exit=false
check_latest_version=false
logdir=$cloudbase\log\
user_data_plugins=cloudbaseinit.plugins.common.userdataplugins.cloudconfig.CloudConfigPlugin
cloud_config_plugins=hostname
"@
Set-Content -Encoding Ascii "$cloudbase\conf\cloudbase-init.conf" @"
$common
logfile=cloudbase-init.log
plugins=cloudbaseinit.plugins.common.networkconfig.NetworkConfigPlugin,cloudbaseinit.plugins.common.userdata.UserDataPlugin
"@
Set-Content -Encoding Ascii "$cloudbase\conf\cloudbase-init-unattend.conf" @"
$common
logfile=cloudbase-init-unattend.log
plugins=cloudbaseinit.plugins.common.userdata.UserDataPlugin
"@

# Iglu's own programs. Copied, not moved, so that they get this folder's rights.
New-Item -ItemType Directory -Force "$programs\python", $state | Out-Null
Copy-Item "$PSScriptRoot\iglu-agent.exe", "$PSScriptRoot\iglu-data.exe" $programs
Copy-Item "$PSScriptRoot\iglu_data.py" "$programs\python"
Copy-Item "$PSScriptRoot\start-here.html" $programs
# The terminal in the browser (spec §12.15), as in a Linux igloo.
Copy-Item (Get-Pinned ttyd.exe 'https://github.com/tsl0922/ttyd/releases/download/1.7.7/ttyd.win32.exe' `
        E33A27501B10B96981335BCBA938B1145C7F52551A343E72160F00AB71832B37) $programs
# mise switches between the language versions that people choose (spec §12.22). The
# folders are those of internal/agent/runtimes_windows.go. What is named here goes
# before the languages of this template.
Expand-Archive -Force (Get-Pinned mise.zip 'https://github.com/jdx/mise/releases/download/v2026.12.14/mise-v2026.12.14-windows-x64.zip' `
        8770A22F4506C69FCE25B1E0CA0704129AFFA40546AC25C371BAED54684DB286) $work
Copy-Item -Recurse "$work\mise\bin" "$programs\mise"
$versions = 'C:\ProgramData\Iglu\runtimes'
# Git's hooks check commits and pushes with the firm's rules (spec §12.12, §12.21), by
# the script and with the versions of deploy/template/provision.sh. Each Python tool has
# an environment of its own; copied files get the rights of the folder they come to.
$tools = "$programs\tools"
New-Item -ItemType Directory -Force $tools, "$programs\prettier", "$programs\hooks" | Out-Null
Expand-Archive -Force (Get-Pinned uv.zip 'https://github.com/astral-sh/uv/releases/download/0.14.0/uv-x86_64-pc-windows-msvc.zip' `
        4599E5FCAB7F4EB1C1524C2EAD0A95F825971B5D32015CDC22477193B4B7E27F) "$work\uv"
Expand-Archive -Force (Get-Pinned gitleaks.zip 'https://github.com/gitleaks/gitleaks/releases/download/v8.30.1/gitleaks_8.30.1_windows_x64.zip' `
        D29144DEFF3A68AA93CED33DDDF84B7FDC26070ADD4AA0F4513094C8332AFC4E) "$work\gitleaks"
Copy-Item "$work\uv\uv.exe", "$work\uv\uvx.exe", "$work\gitleaks\gitleaks.exe" $tools
Copy-Item (Get-Pinned jq.exe 'https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-windows-amd64.exe' `
        A6FC67FEDAF9128A3309A1E2EBB8B986AECCF70122EE46D2CB4849E423F0C627) $tools
$env:UV_TOOL_DIR = "$programs\tool-envs"
$env:UV_TOOL_BIN_DIR = $tools
$env:UV_PYTHON_INSTALL_DIR = "$programs\tool-python"
$env:UV_PYTHON_INSTALL_REGISTRY = '0'
$env:UV_CACHE_DIR = "$work\uv-cache"
$env:UV_LINK_MODE = 'copy'
$env:UV_COMPILE_BYTECODE = '1'
foreach ($tool in 'pre-commit==4.7.0', 'pre-commit-hooks==6.0.0', 'ruff==0.17.8', 'nbstripout==0.9.2') {
    Invoke-Program "$tools\uv.exe" 'tool', 'install', '--managed-python', '--python', '3.12', $tool
}
Copy-Item (Get-Pinned node.exe 'https://nodejs.org/dist/v24.24.0/win-x64/node.exe' `
        48D1892809AC34D21AED7B21B3FBF6D6A4273B34A6637215E02F2D8FCEFCB38E) "$programs\prettier"
Invoke-Program "$env:windir\System32\tar.exe" '-xzf', (Get-Pinned prettier.tgz 'https://registry.npmjs.org/prettier/-/prettier-3.10.3.tgz' `
        FFA3B7561988ECF005BF73684C2A04364470F11C8C12834224BC8915D797467C), '--strip-components=1', '-C', "`"$programs\prettier`""
New-Item -ItemType HardLink -Path "$tools\prettier.exe" -Target "$programs\iglu-agent.exe" | Out-Null # Wrapped, in internal/agent
$hook = [IO.File]::ReadAllText("$PSScriptRoot\pre-commit").Replace("`r`n", "`n") # Git's shell reads no other line ends
foreach ($name in 'pre-commit', 'pre-push') { [IO.File]::WriteAllText("$programs\hooks\$name", $hook) }
$variables = @{
    IGLU_CODE_QUALITY      = 'C:/ProgramData/Iglu/public/code-quality'
    IGLU_HOOKS_SPOOL       = 'C:/ProgramData/Iglu/hooks'
    IGLU_SCAN              = 'C:/ProgramData/Iglu/run/scan'
    MISE_DATA_DIR          = 'C:\ProgramData\Iglu\mise'
    MISE_SYSTEM_CONFIG_DIR = 'C:\ProgramData\Iglu\public\mise'
    MISE_AUTO_INSTALL      = '0' # versions come from Iglu alone
    MISE_OFFLINE           = '1'
    # The kernels of those versions. Jupyter reads C:\ProgramData\jupyter only where it is
    # told that others cannot write there, which the agent sees to.
    JUPYTER_USE_PROGRAMDATA = '1'
}
$machine = 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment'
$path = (Get-Item $machine).GetValue('Path', '', 'DoNotExpandEnvironmentNames')
$variables.Path = "$versions\.wrappers;$($variables.MISE_DATA_DIR)\shims;$path;$programs\mise;$tools"
foreach ($name in $variables.Keys) {
    Set-ItemProperty $machine -Name $name -Value $variables[$name] -Type $(if ($name -eq 'Path') { 'ExpandString' } else { 'String' })
}
# The versions that are in the template already (iglu-admin template build --runtimes).
$baked = Get-Item "$PSScriptRoot\*\runtimes.list"
if ($baked) {
    & "$programs\iglu-agent.exe" bake-runtimes $baked.DirectoryName
    if ($LASTEXITCODE) { throw 'the language versions could not be put in' }
}
Copy-Item "$PSScriptRoot\pins.ps1" $programs
# What the agent makes a team template with (spec §12.16): the last steps of this build,
# and syft, which lists the parts of programs without the internet.
New-Item -ItemType Directory -Force "$programs\publish" | Out-Null
Copy-Item "$PSScriptRoot\inventory.ps1", "$PSScriptRoot\sysprep.ps1", "$PSScriptRoot\unattend.xml" "$programs\publish"
Expand-Archive -Force (Get-Pinned syft.zip 'https://github.com/anchore/syft/releases/download/v1.58.0/syft_1.58.0_windows_amd64.zip' `
        DED1DC54FFA38B527EC49D075AE3725ED1B772582C0388A848CFDAEBBAE73D5F) "$work\syft"
Copy-Item "$work\syft\syft.exe" "$programs\publish"
# The agent is the SSH server for editors on people's own computers (spec §26.3), so
# Windows' own stays off. Its program for file transfers is an option of Windows 11.
if (-not (Test-Path "$env:windir\System32\OpenSSH\sftp-server.exe")) {
    Write-Host 'installing OpenSSH'
    Add-WindowsCapability -Online -Name 'OpenSSH.Server~~~~0.0.1.0' | Out-Null
}
Stop-Service -Name sshd
Set-Service -Name sshd -StartupType Disabled
# The tutorial on the desktop (spec §29.3).
Set-Content -Encoding Ascii 'C:\Users\Public\Desktop\Start here.url' "[InternetShortcut]`r`nURL=file:///C:/Program%20Files/Iglu/start-here.html"
Import-Certificate -FilePath "$PSScriptRoot\iglu-internal-ca.pem" -CertStoreLocation Cert:\LocalMachine\Root | Out-Null

# VS Code installs what is in this folder when somebody first opens it. The agent
# reads the list, so that the firm's allowed extensions always include them.
$shipped = 'C:\Program Files\Microsoft VS Code\bootstrap\extensions'
New-Item -ItemType Directory -Force $shipped | Out-Null
Copy-Item "$PSScriptRoot\iglu.vsix" $shipped
Set-ItemProperty "$shipped\iglu.vsix" IsReadOnly $false # Windows copies that from the CD too
# It has the editor format with the firm's rules (spec §12.21), which are elsewhere here.
Add-Type -AssemblyName System.IO.Compression, System.IO.Compression.FileSystem
$vsix = [IO.Compression.ZipFile]::Open("$shipped\iglu.vsix", 'Update')
$from = [IO.StreamReader]::new($vsix.GetEntry('extension/package.json').Open())
$package = $from.ReadToEnd().Replace('/etc/iglu/code-quality/', "$($variables.IGLU_CODE_QUALITY)/")
$from.Dispose()
$vsix.GetEntry('extension/package.json').Delete()
$to = [IO.StreamWriter]::new($vsix.CreateEntry('extension/package.json').Open())
$to.Write($package)
$to.Dispose()
$vsix.Dispose()
Set-Content -Encoding Ascii "$programs\extensions" 'iglu.iglu'
function Add-Extension([string]$id, [string]$path, [string]$sha256) {
    Copy-Item (Get-Pinned "$id.vsix" "https://open-vsx.org/api/$path" $sha256) $shipped
    Add-Content -Encoding Ascii "$programs\extensions" $id
}
Add-Extension charliermarsh.ruff 'charliermarsh/ruff/win32-x64/2026.102.0/file/charliermarsh.ruff-2026.102.0@win32-x64.vsix' `
    3F2D54E70DE9F7461756A20221C8BF40F597BB41A72C69990116EF2A00CC85A2
Add-Extension esbenp.prettier-vscode 'esbenp/prettier-vscode/12.4.0/file/esbenp.prettier-vscode-12.4.0.vsix' `
    FB730EA4306D09CDC0A3AAA9E9BAAE28058CC97A4FBFCE8B056B377A0639A9FE
if ($build.languages -contains 'python') {
    Add-Extension ms-python.python 'ms-python/python/win32-x64/2026.14.0/file/ms-python.python-2026.14.0@win32-x64.vsix' `
        57AA8341BA06C22A731A7F3C9C4762427CA8AEE28A96BB67DCAAC58C63AA7663
    Add-Extension ms-python.debugpy 'ms-python/debugpy/win32-x64/2026.6.0/file/ms-python.debugpy-2026.6.0@win32-x64.vsix' `
        F4A8BA033ACC9A1E14BF53F124D8D0848318702BBB161F2A5E47AE3D3D756A67
    Add-Extension ms-toolsai.jupyter 'ms-toolsai/jupyter/2025.9.1/file/ms-toolsai.jupyter-2025.9.1.vsix' `
        110660656944C4AB0FF687DB488C2E8C59C67EC121DCF09BCAA54B6EDD9CE71F
}

# git asks the agent for a credential (spec §10), for the two providers only, and
# not its own manager. Certificates are Windows' business; lists of revoked ones
# are mostly out of an igloo's reach. The igloo has one user, but a clone is made
# by the agent (safe.directory). Files keep the line ends that they have in the
# repository, as in a Linux igloo and as the firm's checks want them (spec §12.21).
$git = 'C:\Program Files\Git\cmd\git.exe'
Invoke-Program $git 'config', '--system', '--unset-all', 'credential.helper' 0, 5 # 5: there is none
$settings = [ordered]@{ 'core.hooksPath' = "$programs\hooks".Replace('\', '/'); 'core.autocrlf' = 'input'; 'http.sslBackend' = 'schannel'; 'http.schannelCheckRevoke' = 'best-effort'; 'safe.directory' = '*' }
foreach ($server in 'https://github.com', 'https://dev.azure.com') {
    $settings["credential.$server.helper"] = '!"C:/Program Files/Iglu/iglu-agent.exe" git-credential'
    $settings["credential.$server.useHttpPath"] = 'true'
}
foreach ($name in $settings.Keys) {
    & $git config --system $name ($settings[$name] -replace '"', '\"')
    if ($LASTEXITCODE) { throw "git config $name" }
}

# The agent's service. seal.ps1 has it start by itself.
$service = "`"$programs\iglu-agent.exe`" -iglu $($build.iglu_url) -build-id $($build.build_id)"
New-Service -Name iglu-agent -DisplayName 'Iglu agent' -BinaryPathName $service -StartupType Manual | Out-Null
Invoke-Program sc.exe 'failure', 'iglu-agent', 'reset=', '0', 'actions=', 'restart/5000'
Set-Service -Name cloudbase-init -StartupType Manual
# Iglu reaches SSH, the agent, the terminal, the desktop and the hosted sites. Which addresses may is up
# to the igloo's firewall on Proxmox (spec §7).
New-NetFirewallRule -Name iglu -DisplayName 'Iglu' -Direction Inbound -Protocol TCP -LocalPort 22, 8081, 8084, 3389, '40000-41999' -Action Allow | Out-Null

function Set-Machine([string]$key, [string]$name, $value) {
    if (-not (Test-Path "HKLM:\$key")) { New-Item -Path "HKLM:\$key" -Force | Out-Null }
    Set-ItemProperty -Path "HKLM:\$key" -Name $name -Value $value
}
# Windows 11 runs no scripts by itself, and so not PowerShell's profiles, one of
# which records typed commands (spec §12.13). Windows Server has this already.
Set-Machine 'SOFTWARE\Microsoft\PowerShell\1\ShellIds\Microsoft.PowerShell' ExecutionPolicy 'RemoteSigned'
Set-Machine 'SOFTWARE\Policies\Microsoft\VSCode' UpdateMode 'none' # a new template brings the next version
if ($build.languages -contains 'nvidia') { # programs in a remote desktop would draw with the processor
    # https://learn.microsoft.com/en-us/azure/virtual-desktop/graphics-enable-gpu-acceleration
    Set-Machine 'SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services' bEnumerateHWBeforeSW 1
}
# No questions and no wait at the first sign-in.
Set-Machine 'SOFTWARE\Policies\Microsoft\Windows\OOBE' DisablePrivacyExperience 1
Set-Machine 'SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System' EnableFirstLogonAnimation 0
Set-Machine 'SOFTWARE\Policies\Microsoft\Edge' HideFirstRunExperience 1
New-Item -Path 'HKLM:\SYSTEM\CurrentControlSet\Control\Network\NewNetworkWindowOff' -Force | Out-Null
# An igloo that falls asleep answers nobody.
foreach ($what in '/hibernate off', '/change standby-timeout-ac 0', '/change monitor-timeout-ac 0') {
    Invoke-Program powercfg.exe $what.Split(' ')
}

# What memory holds of the secrets (D-1011) may pass through the paging file, which
# is on the disk that save points copy.
Invoke-Program fsutil.exe 'behavior', 'set', 'encryptpagingfile', '1'

# The firm's own programs, such as Office.
if ($build.programs) {
    & "$PSScriptRoot\$($build.programs)\install.ps1"
    if ($LASTEXITCODE -and $LASTEXITCODE -ne 3010) { throw "the firm's install.ps1 ended with $LASTEXITCODE" }
}
# Both PowerShells read this first; the second is there if the firm installs it.
foreach ($folder in "$PSHOME", 'C:\Program Files\PowerShell\7') {
    if (Test-Path $folder) { Add-Content -Encoding Ascii "$folder\profile.ps1" "& '$programs\pins.ps1'" }
}
exit 0 # not what the last program ended with
