package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func (a *AntigravityAdapter) settingsJSONPath() string {
	return filepath.Join(a.CLIDir, "settings.json")
}

func (a *AntigravityAdapter) configJSONPath() string {
	return filepath.Join(a.ConfigDir, "config.json")
}

func (a *AntigravityAdapter) readSettingsJSON() map[string]any {
	raw, err := os.ReadFile(a.settingsJSONPath())
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func (a *AntigravityAdapter) readConfigJSON() map[string]any {
	raw, err := os.ReadFile(a.configJSONPath())
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (a *AntigravityAdapter) GetPolicy() (*PolicyConfig, error) {
	settings := a.readSettingsJSON()
	cfg := a.readConfigJSON()
	userSettings, _ := cfg["userSettings"].(map[string]any)
	if userSettings == nil {
		userSettings = map[string]any{}
	}

	pol := &PolicyConfig{
		Harness:           a.ID(),
		DefaultModel:      strField(settings, "model"),
		ToolPermission:    strField(settings, "toolPermission"),
		TrustedWorkspaces: toStringSlice(settings["trustedWorkspaces"]),

		AutoExecutionPolicy:    strField(userSettings, "autoExecutionPolicy"),
		NonWorkspaceFileAccess: strField(userSettings, "nonWorkspaceFileAccessPolicy"),
		BrowserJSPolicy:        strField(userSettings, "browserJsExecutionPolicy"),
		PermissionPreset:       strField(userSettings, "permissionPreset"),
		Raw: map[string]any{
			"settings":     settings,
			"userSettings": userSettings,
		},
	}
	if b, ok := userSettings["enableTerminalSandbox"].(bool); ok {
		pol.SandboxEnabled = b
	}
	if grants, ok := userSettings["globalPermissionGrants"].(map[string]any); ok {
		pol.AllowList = toStringSlice(grants["allow"])
		pol.DenyList = toStringSlice(grants["deny"])
	}
	return pol, nil
}

func (a *AntigravityAdapter) SetPolicy(key, value string) (*PolicyConfig, error) {
	k := strings.TrimSpace(key)
	v := strings.TrimSpace(value)

	writeSettings := func(m map[string]any) error {
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		return writeAtomic(a.settingsJSONPath(), append(b, '\n'))
	}
	writeConfig := func(m map[string]any) error {
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		return writeAtomic(a.configJSONPath(), append(b, '\n'))
	}

	switch k {
	case "defaultModel", "model":
		s := a.readSettingsJSON()
		s["model"] = v
		if err := writeSettings(s); err != nil {
			return nil, err
		}
	case "toolPermission":
		s := a.readSettingsJSON()
		s["toolPermission"] = v
		if err := writeSettings(s); err != nil {
			return nil, err
		}
	case "sandboxEnabled", "enableTerminalSandbox":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid boolean for %s: %s", k, v)
		}
		c := a.readConfigJSON()
		us, _ := c["userSettings"].(map[string]any)
		if us == nil {
			us = map[string]any{}
		}
		us["enableTerminalSandbox"] = b
		c["userSettings"] = us
		if err := writeConfig(c); err != nil {
			return nil, err
		}
	case "autoExecutionPolicy", "nonWorkspaceFileAccess", "nonWorkspaceFileAccessPolicy",
		"browserJsPolicy", "browserJsExecutionPolicy", "permissionPreset":
		targetKey := k
		if k == "nonWorkspaceFileAccess" {
			targetKey = "nonWorkspaceFileAccessPolicy"
		} else if k == "browserJsPolicy" {
			targetKey = "browserJsExecutionPolicy"
		}
		c := a.readConfigJSON()
		us, _ := c["userSettings"].(map[string]any)
		if us == nil {
			us = map[string]any{}
		}
		us[targetKey] = v
		c["userSettings"] = us
		if err := writeConfig(c); err != nil {
			return nil, err
		}
	case "allowAdd", "allowRemove", "denyAdd", "denyRemove":
		if v == "" {
			return nil, fmt.Errorf("empty rule value for %s", k)
		}
		c := a.readConfigJSON()
		us, _ := c["userSettings"].(map[string]any)
		if us == nil {
			us = map[string]any{}
		}
		grants, _ := us["globalPermissionGrants"].(map[string]any)
		if grants == nil {
			grants = map[string]any{}
		}
		listKey := "allow"
		if strings.HasPrefix(k, "deny") {
			listKey = "deny"
		}
		cur := toStringSlice(grants[listKey])
		var next []string
		if strings.HasSuffix(k, "Add") {
			exists := false
			for _, item := range cur {
				if item == v {
					exists = true
				}
				next = append(next, item)
			}
			if !exists {
				next = append(next, v)
			}
		} else {
			for _, item := range cur {
				if item != v {
					next = append(next, item)
				}
			}
		}
		if next == nil {
			next = []string{}
		}
		grants[listKey] = next
		us["globalPermissionGrants"] = grants
		c["userSettings"] = us
		if err := writeConfig(c); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown policy key: %s", k)
	}
	return a.GetPolicy()
}
