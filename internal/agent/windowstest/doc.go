// Package windowstest tries the agent on a real Windows machine (spec §12.18):
// as its service, with Iglu played by the test, a real remote desktop session and
// a real file share. .github/workflows/windows.yml runs it as LocalSystem on a
// machine that is thrown away; it changes accounts, the registry and the trusted
// certificates of the machine it runs on, so do not run it on your own.
package windowstest
