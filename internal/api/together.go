package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"reflect"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// recordedTogether names the operations that change nothing outside Iglu's
// own database, governed ones apart. guard runs each in one transaction with
// the audit events it records (spec §21, D-971). An operation that also does
// something elsewhere, or takes long, is not here: its handler calls together
// for the part that is a change of the database. SignInBreakGlass is not here
// either: it has to work when something is broken, which may be the log.
var recordedTogether = map[string]bool{
	"CreateAccessRequest": true, "WithdrawAccessRequest": true, "DecideAccessRequest": true,
	"CreateAccessReview": true, "DecideReviewItem": true,
	"ActivateMyRole": true, "RevokeAdminSessions": true, "SignOutUser": true,
	"SuspendUser": true, "ReinstateUser": true, "MergeUser": true, "UnlinkUserIdentity": true, "UnlinkIdentity": true, "UnlinkAdoPush": true,
	"SetGroupOwners": true, "RevokePendingUser": true, "RevokeScimToken": true,
	"ApproveDeviceRequest": true, "DenyDeviceRequest": true, "GetDeviceToken": true, "RevokeDeviceToken": true, "RevokeMyCliToken": true,
	"AddMySshKey": true, "RemoveMySshKey": true,
	"CreatePersonalSecret": true, "ChangePersonalSecret": true, "DeletePersonalSecret": true,
	"PutMyDataCredential": true, "DeleteMyDataCredential": true,
	"SetMyDotfiles": true, "ClearMyDotfiles": true, "UseMySettingsSync": true, "ClearMySettingsSync": true,
	"ImportIglooSettings": true, "DeleteIglooDefinition": true, "AcknowledgeAIPolicy": true,

	"CreateDataAccessRequest": true, "WithdrawDataAccessRequest": true, "DecideDataAccessRequest": true,
	"GrantDataAccess": true, "RevokeDataGrant": true, "AttachIglooData": true, "DetachIglooData": true,
	"CreateBarrierCrossing": true, "RequestBarrierCrossing": true, "DecideBarrierCrossing": true,
	"AskForCommands": true, "DecideCommandRequest": true, "RequestDuplicate": true,
	"ShareIgloo": true, "EndIglooShare": true, "EndSupportAccess": true,
	"InviteToIgloo": true, "WithdrawCollabRequest": true, "JoinCollabSession": true, "SetCollabRole": true, "RemoveCollabGuest": true, "EndCollabSession": true,

	"RejectChangeRequest": true, "ReviewChangeRequest": true, "WithdrawChangeRequest": true,
	"AskBudgetTopUp": true, "DecideBudgetTopUp": true,
	"AcknowledgeAlert": true, "AssignAlert": true, "ResolveAlert": true, "MarkAlertFalsePositive": true,
	"ChangeClusterNode": true, "DrainClusterNode": true, "ReturnClusterNode": true, "RecoverClusterNode": true,
	"StartAgentRollout": true, "PauseAgentRollout": true, "ResumeAgentRollout": true,
	"AddRuntimeMetadata": true, "PauseRuntimeRollout": true, "ResumeRuntimeRollout": true,
	"SetFeatureFlag": true, "SetSetupStep": true, "UploadRepoTemplateArchive": true, "UploadTutorialImage": true,
	"SendProblemReport": true, "CloseProblemReport": true,
	"SetHomeFeatures": true,
}

// lookedUpFirst names the governed operations that ask the firm's directory
// about people, one by one. No transaction waits for that: the
// handlers call together for each person instead.
var lookedUpFirst = map[string]bool{"CreatePendingUser": true, "InvitePendingMember": true, "ImportPendingUsers": true, "ImportGroupMembers": true}

// together runs change in one transaction with the audit events it records:
// both stay, or neither does. In the middle of another change it is part of
// that one's transaction.
func (s *Server) together(ctx context.Context, change func(ctx context.Context) error) error {
	if s.audit == nil || store.InTx(ctx) {
		return change(ctx)
	}
	return s.audit.InTx(ctx, change)
}

// recording runs one change together with the event that records it.
func (s *Server) recording(ctx context.Context, e audit.Event, change func(ctx context.Context) error) error {
	return s.together(ctx, func(ctx context.Context) error {
		if err := change(ctx); err != nil {
			return err
		}
		s.record(ctx, e)
		return nil
	})
}

// answerTogether is together for a whole operation.
func (s *Server) answerTogether(ctx context.Context, operation string, handle func(ctx context.Context) (any, error)) (any, error) {
	var answer any
	var failed error
	err := s.together(ctx, func(ctx context.Context) error {
		answer, failed = handle(ctx)
		return failed
	})
	if err != nil && failed == nil && refuses(operation, answer) {
		// It changed nothing, so the refusal stands: a name that is taken ends
		// the transaction as surely as a fault does.
		if !errors.Is(err, pgx.ErrTxCommitRollback) {
			slog.ErrorContext(ctx, "the audit events of a refusal were not written", "event", "audit.write_failed", "operation", operation, "error", err.Error())
		}
		return answer, nil
	}
	return answer, err
}

// refuses says whether an operation's answer is a refusal.
func refuses(operation string, answer any) bool {
	if answer == nil {
		return false
	}
	rec := &recorded{header: http.Header{}}
	reflect.ValueOf(answer).MethodByName("Visit" + operation + "Response").Call([]reflect.Value{reflect.ValueOf(rec)})
	return !rec.ok()
}
