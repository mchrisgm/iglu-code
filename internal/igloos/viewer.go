package igloos

import (
	"cmp"
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// ViewFiles lists a folder of an igloo's home for security's read-only
// viewer (spec §15.2). Listing is not audited; each file opened is.
func (s *Service) ViewFiles(ctx context.Context, ig Igloo, path string) (agentapi.Listing, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	var l agentapi.Listing
	if err == nil {
		l, err = agent.Files(ctx, path)
	}
	if err != nil {
		v, err := s.viewDisk(ctx, ig, hostapi.View{Path: path}, err)
		if v.Listing != nil {
			l = *v.Listing
		}
		return l, err
	}
	return l, nil
}

// viewDisk reads a stopped igloo's disk through its node's iglu-hostd when
// the agent did not answer (spec §15.2). It returns the agent's own error
// when the agent did answer, the container runs, or there is no helper.
func (s *Service) viewDisk(ctx context.Context, ig Igloo, v hostapi.View, agentErr error) (hostapi.Viewed, error) {
	if _, refused := errors.AsType[*agentapi.Refused](agentErr); refused || s.Drives == nil || !ig.Vmid.Valid || ig.Node == "" {
		return hostapi.Viewed{}, agentErr
	}
	host, err := s.Drives.Hosts.For(ig.Node)
	if err != nil {
		return hostapi.Viewed{}, agentErr
	}
	// Mounting a running container's disk would read it under its own kernel.
	if runs, err := s.containerRuns(ctx, ig); err != nil || runs {
		return hostapi.Viewed{}, errors.Join(agentErr, err)
	}
	// Nor does a node read a file system that somebody else may have made: a
	// container's is the node's own, a virtual machine's is its owner's.
	if IsVM(ig.WorkspaceKind) {
		return hostapi.Viewed{}, &agentapi.Refused{Status: http.StatusConflict, Message: "the files of a stopped virtual machine cannot be read here, but its forensic save points hold them"}
	}
	v.VMID = int(ig.Vmid.Int32)
	viewed, err := host.ViewFiles(ctx, v)
	if e, ok := errors.AsType[*hostapi.Error](err); ok && (e.Status == 400 || e.Status == 403) {
		return viewed, &agentapi.Refused{Status: e.Status, Message: e.Message}
	} else if ok && e.Status == 404 && e.Message == "there is no such file or folder" {
		return viewed, &agentapi.Refused{Status: e.Status, Message: e.Message}
	} else if err != nil {
		return viewed, errors.Join(agentErr, err)
	}
	return viewed, nil
}

// ViewFile reads the start of one file of an igloo's home for the viewer and
// records igloo.file_view.
func (s *Service) ViewFile(ctx context.Context, ig Igloo, path string, by audit.Event) (agentapi.FileContent, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	var f agentapi.FileContent
	if err == nil {
		f, err = agent.File(ctx, path)
	}
	if err != nil {
		v, derr := s.viewDisk(ctx, ig, hostapi.View{Path: path, Read: true}, err)
		if derr != nil || v.File == nil {
			return f, cmp.Or(derr, err)
		}
		f = *v.File
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.file_view", "igloo", ig.ID.String(), audit.Success
	by.Details = map[string]any{"owner": ig.OwnerID.String(), "path": f.Path, "bytes": f.Size}
	return f, s.audit.Write(ctx, by)
}

// SharedFiles lists a folder of a running igloo's work folder through its
// agent; SharedFile and SharedLog read from it the same way. They are for
// people its owner shares it with and for support staff (spec §12.14, §20).
// Who may, and which names are hidden, is the caller's to check.
func (s *Service) SharedFiles(ctx context.Context, ig Igloo, path string) (l agentapi.Listing, err error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return l, err
	}
	return agent.SharedFiles(ctx, path)
}

// Linked says whether a path in a running igloo's work folder is a link or
// goes through one, which could lead a guest out of what is shared.
func (s *Service) Linked(ctx context.Context, ig Igloo, path string) (bool, error) {
	_, err := s.SharedFiles(ctx, ig, path)
	if _, refused := errors.AsType[*agentapi.Refused](err); refused {
		return agentapi.IsLink(err), nil // a file is no folder, and one yet to be made is not there
	}
	return false, err
}

// SharedFile is SharedFiles for the start of one file.
func (s *Service) SharedFile(ctx context.Context, ig Igloo, path string) (f agentapi.FileContent, err error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return f, err
	}
	return agent.SharedFile(ctx, path)
}

// SharedLog lists the last commits of the repository in dir, a folder
// directly under the work folder.
func (s *Service) SharedLog(ctx context.Context, ig Igloo, dir string) (l agentapi.Log, err error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return l, err
	}
	return agent.SharedLog(ctx, dir)
}
