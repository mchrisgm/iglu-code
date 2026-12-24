package secrets

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// kvPath is a mount or a prefix in a key/value store.
var kvPath = regexp.MustCompile(`^[0-9A-Za-z_-]+(/[0-9A-Za-z_-]+)*$`)

// FromEnv returns the secrets store the environment names (spec §12.10, §37),
// nil without one, and what is wrong with the environment. It does not
// contact the store.
func FromEnv(getenv func(string) string) (Vault, []string) {
	azure, addr := getenv("AZURE_KEYVAULT_URL"), getenv("IGLU_VAULT_ADDR")
	switch {
	case azure != "" && addr != "":
		return nil, []string{"AZURE_KEYVAULT_URL and IGLU_VAULT_ADDR are both set, and Iglu reads one secrets store: unset one of them"}
	case azure != "":
		vault, err := azureFromEnv(azure, getenv)
		if err != nil {
			return nil, []string{"AZURE_KEYVAULT_URL: " + err.Error()}
		}
		return vault, nil
	case addr != "":
		return kvFromEnv(addr, getenv)
	}
	return nil, nil
}

func azureFromEnv(raw string, getenv func(string) string) (*KeyVault, error) {
	u, err := VaultURL(raw)
	if err != nil {
		return nil, err
	}
	cred, err := Credential(getenv)
	if err != nil {
		return nil, fmt.Errorf("the Key Vault identity: %w", err)
	}
	return NewKeyVault(u, cred, Timed(nil))
}

func kvFromEnv(addr string, getenv func(string) string) (Vault, []string) {
	cfg := KVConfig{Mount: cmp.Or(getenv("IGLU_VAULT_MOUNT"), "secret"), Prefix: cmp.Or(getenv("IGLU_VAULT_PREFIX"), "iglu/"), Namespace: getenv("IGLU_VAULT_NAMESPACE"),
		RoleID: getenv("IGLU_VAULT_ROLE_ID"), SecretIDFile: getenv("IGLU_VAULT_SECRET_ID_FILE"), CAFile: getenv("IGLU_VAULT_CA_FILE")}
	var problems []string
	var err error
	if cfg.Address, err = VaultURL(addr); err != nil {
		problems = append(problems, "IGLU_VAULT_ADDR must be an https address without a path, such as https://vault.firm.example:8200")
	}
	if !kvPath.MatchString(strings.Trim(cfg.Mount, "/")) {
		problems = append(problems, "IGLU_VAULT_MOUNT must be the path the key/value engine is mounted at, such as secret")
	}
	if p := strings.Trim(cfg.Prefix, "/"); p != "" && !kvPath.MatchString(p) {
		problems = append(problems, "IGLU_VAULT_PREFIX must be a path of letters, digits, dashes and underscores, such as iglu/, or / for none")
	}
	if cfg.RoleID == "" {
		problems = append(problems, "IGLU_VAULT_ROLE_ID is needed with IGLU_VAULT_ADDR: the role ID of Iglu's AppRole")
	}
	if raw, err := os.ReadFile(cfg.SecretIDFile); !filepath.IsAbs(cfg.SecretIDFile) || err != nil || strings.TrimSpace(string(raw)) == "" {
		problems = append(problems, "IGLU_VAULT_SECRET_ID_FILE must be the absolute path of a file Iglu can read that holds the AppRole's secret ID")
	}
	if len(problems) > 0 {
		return nil, problems
	}
	vault, err := NewKVStore(cfg)
	if err != nil {
		return nil, []string{"IGLU_VAULT_CA_FILE: " + err.Error()}
	}
	return vault, nil
}

// Explain says in words for a screen why name could not be read, without the
// store's own words, which belong in the log.
func Explain(name string, err error) string {
	switch {
	case errors.Is(err, ErrNoVault):
		return "Iglu has no secrets store, which would hold " + name + "."
	case errors.Is(err, ErrNoSecret):
		return "The secrets store has no secret " + name + ", or it is empty."
	}
	return "The secrets store did not answer or refused, so Iglu could not read " + name + ". Try again in a few minutes."
}
