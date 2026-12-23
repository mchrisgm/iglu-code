package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// configRepo reads which repository the configuration goes to (spec §13.4)
// and its token, at each use, so that a change works at once.
func configRepo(config *settings.Service, vault secrets.Vault) func(context.Context) (configio.GitRepo, error) {
	return func(ctx context.Context) (configio.GitRepo, error) {
		var repo configio.GitRepo
		var ref string
		if err := errors.Join(config.Decode("configio.git_repo", &repo.URL), config.Decode("configio.git_branch", &repo.Branch),
			config.Decode("configio.git_token_ref", &ref)); err != nil || repo.URL == "" {
			return repo, err
		}
		if ref == "" || vault == nil {
			return repo, &configio.Problem{Message: "Iglu needs a token for the repository. Keep one in Key Vault and name it in the setting “Configuration repository token”."}
		}
		token, err := vault.Secret(ctx, ref)
		if err != nil {
			slog.WarnContext(ctx, "the configuration repository's token was not read", "event", "config.git_token_failed", "error", err.Error())
			return repo, &configio.Problem{Message: fmt.Sprintf("Iglu could not read %s from Key Vault.", ref)}
		}
		repo.Token = strings.TrimSpace(token)
		return repo, nil
	}
}

// mockConfigRepo is mock mode's configuration repository, in memory: set up,
// and with a file a colleague edits after Iglu's first commit (spec §30).
func mockConfigRepo(ctx context.Context, config *settings.Service) (configio.GitHost, error) {
	for key, value := range map[string]string{"configio.git_repo": "https://git.mock.invalid/platform/iglu-config", "configio.git_token_ref": "config-repo-token"} { //nolint:gosec // G101: the name of mock mode's made-up secret
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		if err := config.Set(ctx, key, raw); err != nil {
			return nil, fmt.Errorf("mock %s: %w", key, err)
		}
	}
	return &configio.MockGit{Edit: func(files map[string][]byte) {
		const path = "groups/research.yaml"
		var group map[string]any
		if yaml.Unmarshal(files[path], &group) != nil || group == nil {
			return
		}
		group["description"] = "Models, back-tests and the research notebooks behind them."
		if edited, err := yaml.Marshal(group); err == nil {
			files[path] = edited
		}
	}}, nil
}
