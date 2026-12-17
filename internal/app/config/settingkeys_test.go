package config

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const weatherTool = "[tool.weather]\ndescription = \"report the weather\"\ncommand = [\"true\"]\n"

func settingKeysByName(t *testing.T, global string) map[string]SettingKey {
	t.Helper()

	settings, _, err := loadWithSettings(t, global)
	if err != nil {
		t.Fatal(err)
	}
	keys := make(map[string]SettingKey)
	for _, key := range settings.SettingKeys() {
		if _, isRepeated := keys[key.Name]; isRepeated {
			t.Errorf("%s is listed twice", key.Name)
		}
		keys[key.Name] = key
	}
	return keys
}

func TestSettingKeysNameEveryTable(t *testing.T) {
	keys := settingKeysByName(t, weatherTool)

	for name, want := range map[string]SettingKey{
		"agent.model":                        {Name: "agent.model"},
		"agent.round_robin":                  {Name: "agent.round_robin", IsAppendable: true},
		"grants.read":                        {Name: "grants.read", IsAppendable: true},
		"debug.stalls":                       {Name: "debug.stalls", IsBoolean: true},
		"default.caps":                       {Name: "default.caps"},
		"experimental.render_image_previews": {Name: "experimental.render_image_previews", IsBoolean: true},
		"experimental.shared_history":        {Name: "experimental.shared_history", IsBoolean: true},
		"ui.theme.dark.accent":               {Name: "ui.theme.dark.accent"},
		"ui.theme.tool":                      {Name: "ui.theme.tool"},
		"tool.bash.host_network":             {Name: "tool.bash.host_network"},
		"tool.fetch.permission":              {Name: "tool.fetch.permission"},
		"tool.weather.enabled":               {Name: "tool.weather.enabled", IsBoolean: true},
		"tool.weather.command":               {Name: "tool.weather.command", IsAppendable: true},
	} {
		if got, isListed := keys[name]; !isListed || got != want {
			t.Errorf("%s: got %+v, listed %t", name, got, isListed)
		}
	}

	for _, name := range []string{"version", "tool.weather.host_network", "tool.read.enabled", "tool.bash.command", "agent.rotationFile"} {
		if _, isListed := keys[name]; isListed {
			t.Errorf("%s is listed", name)
		}
	}
}

func TestSettingKeysAreSortedAndReachFields(t *testing.T) {
	settings, _, err := loadWithSettings(t, weatherTool)
	if err != nil {
		t.Fatal(err)
	}
	keys := settings.SettingKeys()
	if !slices.IsSortedFunc(keys, func(first SettingKey, second SettingKey) int { return strings.Compare(first.Name, second.Name) }) {
		t.Error("the setting keys are not sorted")
	}

	for _, key := range keys {
		if strings.HasPrefix(key.Name, "tool.") && !strings.HasPrefix(key.Name, "tool.weather.") {
			continue
		}
		value := reflect.ValueOf(settings)
		for name := range strings.SplitSeq(key.Name, ".") {
			next, isFound := settingField(value, name)
			if !isFound {
				t.Errorf("%s does not reach a field at %q", key.Name, name)
				break
			}
			value = next
		}
	}
}

func TestEveryBooleanAndAppendableSettingKeyIsAccepted(t *testing.T) {
	for name, key := range settingKeysByName(t, weatherTool) {
		var setting string
		switch {
		case key.IsBoolean:
			setting = name + "=true"
		case key.IsAppendable:
			setting = name + "+=~/extra"
		default:
			continue
		}
		if _, _, err := loadWithSettings(t, weatherTool, setting); err != nil {
			t.Errorf("%s: %v", setting, err)
		}
	}
}

func TestSettingKeysSurviveABrokenConfig(t *testing.T) {
	settings, _, err := loadWithSettings(t, weatherTool, "tool.weather.timeout=-1s")
	if err == nil {
		t.Fatal("expected a negative timeout to be refused")
	}
	if !slices.ContainsFunc(settings.SettingKeys(), func(key SettingKey) bool { return key.Name == "ui.currency" }) {
		t.Error("a refused config lists no setting keys")
	}
}
