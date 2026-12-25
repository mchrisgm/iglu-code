package api

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/home"
)

func (s *Server) homeBackup(ctx context.Context) (HomeBackup, error) {
	now, err := s.home.Backups(ctx)
	out := HomeBackup{Passphrase: now.Passphrase, Folder: now.Folder}
	if !now.At.IsZero() {
		out.LastAt = &now.At
	}
	if now.Problem != "" {
		out.Problem = &now.Problem
	}
	return out, err
}

// GetHomeBackup is what the page "Backups" shows.
func (s *Server) GetHomeBackup(ctx context.Context, _ GetHomeBackupRequestObject) (GetHomeBackupResponseObject, error) {
	if s.home == nil {
		return GetHomeBackup404JSONResponse(notHome), nil
	}
	out, err := s.homeBackup(ctx)
	return GetHomeBackup200JSONResponse(out), err
}

// SetHomeBackup saves the passphrase of the backups, the folder for the daily
// ones, or both.
func (s *Server) SetHomeBackup(ctx context.Context, request SetHomeBackupRequestObject) (SetHomeBackupResponseObject, error) {
	if s.home == nil {
		return SetHomeBackup404JSONResponse(notHome), nil
	}
	refused := func(code string, err error) (SetHomeBackupResponseObject, error) {
		if wrong, ok := errors.AsType[*home.WrongError](err); ok {
			return SetHomeBackup400JSONResponse{ErrorJSONResponse{Error: code, Message: wrong.Message}}, nil
		}
		return nil, err
	}
	want := request.Body
	e := audit.Event{Action: "home.backup_setup", TargetType: "home", Outcome: audit.Success}
	if want.Passphrase != nil {
		e.Details = map[string]any{"passphrase": true}
		switch wrong, limited, err := s.enterAgain(ctx, e, deref(want.Passcode)); {
		case wrong:
			return SetHomeBackup403JSONResponse(wrongPasscode), nil
		case limited:
			return SetHomeBackup429JSONResponse(tooManyWrong), nil
		case err != nil:
			return nil, err
		}
		if err := s.recording(ctx, e, func(ctx context.Context) error { return s.home.SetBackupPassphrase(ctx, *want.Passphrase) }); err != nil {
			return refused("weak_passphrase", err)
		}
	}
	if want.Folder != nil {
		folder := *want.Folder
		if folder != "" {
			if err := s.home.BackUpTo(ctx, folder); err != nil {
				return refused("wrong_folder", err)
			}
			s.record(ctx, audit.Event{Action: "home.backup", TargetType: "home", Outcome: audit.Success, Details: map[string]any{"to": folder}})
		}
		e.Details = map[string]any{"folder": folder}
		if err := s.recording(ctx, e, func(ctx context.Context) error { return s.home.SetBackupFolder(ctx, folder) }); err != nil {
			return nil, err
		}
	}
	out, err := s.homeBackup(ctx)
	return SetHomeBackup200JSONResponse(out), err
}

// DownloadHomeBackup makes a backup and gives it to the owner.
func (s *Server) DownloadHomeBackup(ctx context.Context, _ DownloadHomeBackupRequestObject) (DownloadHomeBackupResponseObject, error) {
	if s.home == nil {
		return DownloadHomeBackup404JSONResponse(notHome), nil
	}
	// Made as a whole first: a download that ends in the middle looks like a
	// file, and a slow one would hold the database's moment.
	f, err := os.CreateTemp("", "iglu-backup-*")
	if err != nil {
		return nil, err
	}
	err = os.Remove(f.Name()) // it lives until it is closed
	if err == nil {
		_, err = s.home.OwnBackUp(ctx, f)
	}
	var size int64
	if err == nil {
		size, err = f.Seek(0, io.SeekCurrent)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		if wrong, ok := errors.AsType[*home.WrongError](err); ok {
			return DownloadHomeBackup409JSONResponse{Error: "no_passphrase", Message: wrong.Message}, nil
		}
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "home.backup", TargetType: "home", Outcome: audit.Success, Details: map[string]any{"to": "download"}})
	name := `attachment; filename="` + s.home.BackupName() + `"`
	return DownloadHomeBackup200ApplicationoctetStreamResponse{Body: f, ContentLength: size, Headers: DownloadHomeBackup200ResponseHeaders{ContentDisposition: &name}}, nil
}
