package datasources

import "testing"

func TestAMountCarriesTheSourcesProtocolSettings(t *testing.T) {
	nfs := mounts("", Source{Slug: "s", Type: "nfs", Config: Config{Server: "nas", Export: "/e", NFSVersion: "4.1",
		Options: []string{"nosuid", "sec=krb5"}}}, Use{Mode: "read"})[0].req
	if nfs.NFSVersion != "4.1" || nfs.Sec != "krb5" || nfs.NoDFS {
		t.Errorf("nfs %+v", nfs)
	}
	smb := Source{Slug: "s", Type: "smb", Config: Config{UNC: `\\f\s`}}
	if req := mounts("", smb, Use{Mode: "read"})[0].req; !req.NoDFS || req.NFSVersion != "" {
		t.Errorf("smb %+v", req)
	}
	smb.Config.DFS = true
	if req := mounts("", smb, Use{Mode: "read"})[0].req; req.NoDFS {
		t.Errorf("smb with DFS %+v", req)
	}
}
