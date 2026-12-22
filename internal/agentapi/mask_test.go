package agentapi

import "testing"

func TestMasking(t *testing.T) {
	for _, c := range []struct{ in, log, arguments string }{
		{"curl https://ann:hunter2@git.firm.example/x", "curl https://ann:[masked]@git.firm.example/x", "curl https://ann:[masked]@git.firm.example/x"},
		{"Server=db;Pwd=hunter2;Db=risk", "Server=db;Pwd=[masked];Db=risk", "Server=db;Pwd=[masked];Db=risk"},
		{"used iglu_at_abc-DEF_123 to sign in", "used [masked] to sign in", "used [masked] to sign in"},
		{"python run.py --token s3cret --day 2026-12-22", "python run.py --token s3cret --day 2026-12-22", "python run.py --token [masked] --day 2026-12-22"},
		{"API_KEY='a b' ./load.sh", "API_KEY='a b' ./load.sh", "API_KEY=[masked] ./load.sh"},
		{"python train.py --tokens 512", "python train.py --tokens 512", "python train.py --tokens 512"},
	} {
		if got := MaskLog(c.in); got != c.log {
			t.Errorf("MaskLog(%q) = %q", c.in, got)
		}
		if got := MaskArguments(c.in); got != c.arguments {
			t.Errorf("MaskArguments(%q) = %q", c.in, got)
		}
	}
}
