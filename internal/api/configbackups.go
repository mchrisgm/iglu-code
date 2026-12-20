package api

import (
	"context"
	"os"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"
)

// GetConfigBackups answers with where nightly backups go and those made
// (spec §13.4).
func (s *Server) GetConfigBackups(ctx context.Context, _ GetConfigBackupsRequestObject) (GetConfigBackupsResponseObject, error) {
	out, err := s.configBackups(ctx)
	return GetConfigBackups200JSONResponse(out), err
}

func (s *Server) configBackups(ctx context.Context) (ConfigBackups, error) {
	out := ConfigBackups{RetentionDays: 90}
	if err := s.settings.Decode("configio.backup_path", &out.Path); err != nil {
		return out, err
	}
	if err := s.settings.Decode("configio.backup_retention_days", &out.RetentionDays); err != nil {
		return out, err
	}
	list, err := s.export.Backups(ctx)
	if err != nil {
		return out, err
	}
	out.Backups = make([]struct {
		CreatedAt time.Time          `json:"created_at"`
		Id        openapi_types.UUID `json:"id"`
		Path      string             `json:"path"`
		Present   bool               `json:"present"`
		Sha256    string             `json:"sha256"`
	}, len(list))
	for i, b := range list {
		_, err := os.Stat(b.Path) //nolint:gosec // G703: a path Iglu itself wrote and recorded
		out.Backups[i].CreatedAt, out.Backups[i].Id, out.Backups[i].Path, out.Backups[i].Present, out.Backups[i].Sha256 = b.CreatedAt, mustUUID(b.ID), b.Path, err == nil, b.SHA256
	}
	return out, nil
}
