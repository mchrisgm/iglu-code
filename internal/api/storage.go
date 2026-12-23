package api

import (
	"context"
	"maps"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
)

var noEncryption = Error{Error: "not_found", Message: "There is no storage to check here."}

// GetStorageEncryption answers with whether what Iglu keeps is encrypted at
// rest (spec §18).
func (s *Server) GetStorageEncryption(ctx context.Context, _ GetStorageEncryptionRequestObject) (GetStorageEncryptionResponseObject, error) {
	if s.encryption == nil {
		return GetStorageEncryption404JSONResponse(noEncryption), nil
	}
	st, err := s.encryption.Status(ctx)
	if err != nil {
		return nil, err
	}
	return GetStorageEncryption200JSONResponse(storageEncryption(st, nil)), nil
}

// CheckStorageEncryption asks every node now (spec §18).
func (s *Server) CheckStorageEncryption(ctx context.Context, _ CheckStorageEncryptionRequestObject) (CheckStorageEncryptionResponseObject, error) {
	if s.encryption == nil {
		return CheckStorageEncryption404JSONResponse(noEncryption), nil
	}
	failed, err := s.encryption.Check(ctx)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "storage.check", TargetType: "cluster", Outcome: audit.Success, Details: map[string]any{"unanswered": slices.Sorted(maps.Keys(failed))}})
	st, err := s.encryption.Status(ctx)
	if err != nil {
		return nil, err
	}
	return CheckStorageEncryption200JSONResponse(storageEncryption(st, failed)), nil
}

func storageEncryption(st atrest.Status, failed map[string]string) StorageEncryption {
	out := StorageEncryption{Required: st.Required, Encrypted: st.Encrypted, CheckedAt: st.CheckedAt,
		Problems: append([]string{}, st.Problems...), Items: make([]StorageEncryptionItem, len(st.Items))}
	for i, it := range st.Items {
		out.Items[i] = StorageEncryptionItem{Kind: StorageEncryptionItemKind(it.Kind), Name: it.Name, Where: it.Where, State: StorageEncryptionItemState(it.State),
			Cipher: it.Cipher, KeysLoaded: it.KeysLoaded, Detail: it.Detail, CheckedAt: it.CheckedAt}
	}
	out.Failed = make([]StorageCheckFailure, 0, len(failed))
	for _, node := range slices.Sorted(maps.Keys(failed)) {
		out.Failed = append(out.Failed, StorageCheckFailure{Node: node, Reason: failed[node]})
	}
	return out
}
