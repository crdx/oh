package config

import (
	"encoding"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"crdx.org/oh/internal/app/toolset"
)

type SettingKey struct {
	Name         string
	IsBoolean    bool
	IsAppendable bool
}

var (
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	tomlUnmarshalerType = reflect.TypeFor[toml.Unmarshaler]()
)

func (self Config) ListSettingKeys() []SettingKey {
	var keys []SettingKey
	configValue := reflect.ValueOf(self)
	for index := range configValue.NumField() {
		name, isSetting := resolveSettingName(configValue.Type().Field(index))
		if !isSetting || name == versionSetting || name == toolsSetting {
			continue
		}
		keys = append(keys, settingKeysOf(name, configValue.Field(index))...)
	}
	keys = append(keys, self.listToolSettingKeys()...)

	slices.SortFunc(keys, func(first SettingKey, second SettingKey) int {
		return strings.Compare(first.Name, second.Name)
	})
	return keys
}

func (self Config) listToolSettingKeys() []SettingKey {
	var keys []SettingKey
	for _, bashOnly := range bashOnlySettings {
		keys = append(keys, SettingKey{Name: toolsSetting + ".bash." + bashOnly})
	}
	for _, name := range toolset.GatedNames {
		keys = append(keys, SettingKey{Name: toolsSetting + "." + name + "." + permissionSetting})
	}
	for _, name := range toolset.OptInNames {
		keys = append(keys, SettingKey{Name: toolsSetting + "." + name + "." + enabledSetting, IsBoolean: true})
	}

	for _, name := range slices.Sorted(maps.Keys(self.Tools)) {
		if toolset.IsBuiltin(name) {
			continue
		}
		for _, key := range settingKeysOf(toolsSetting+"."+name, reflect.ValueOf(self.Tools[name])) {
			if !slices.Contains(bashOnlySettings, strings.TrimPrefix(key.Name, toolsSetting+"."+name+".")) {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

func resolveSettingName(field reflect.StructField) (string, bool) {
	if !field.IsExported() {
		return "", false
	}
	name, _, _ := strings.Cut(field.Tag.Get("toml"), ",")
	return name, name != "" && name != "-"
}

func settingKeysOf(name string, value reflect.Value) []SettingKey {
	value = dereference(value)
	if !value.IsValid() || isSettingLeaf(value.Type()) {
		return []SettingKey{buildLeafSettingKey(name, value)}
	}

	var keys []SettingKey
	if value.Kind() == reflect.Map {
		for _, entry := range slices.SortedFunc(slices.Values(value.MapKeys()), func(first reflect.Value, second reflect.Value) int {
			return strings.Compare(first.String(), second.String())
		}) {
			keys = append(keys, settingKeysOf(name+"."+entry.String(), value.MapIndex(entry))...)
		}
		return keys
	}

	for index := range value.NumField() {
		field := value.Type().Field(index)
		if field.Anonymous && field.Tag.Get("toml") == "" {
			keys = append(keys, settingKeysOf(name, value.Field(index))...)
			continue
		}
		if fieldName, isSetting := resolveSettingName(field); isSetting {
			keys = append(keys, settingKeysOf(name+"."+fieldName, value.Field(index))...)
		}
	}
	return keys
}

func dereference(value reflect.Value) reflect.Value {
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if !value.IsNil() {
			value = value.Elem()
			continue
		}
		if value.Kind() == reflect.Interface {
			return reflect.Value{}
		}
		value = reflect.Zero(value.Type().Elem())
	}
	return value
}

func isSettingLeaf(valueType reflect.Type) bool {
	pointerType := reflect.PointerTo(valueType)
	if pointerType.Implements(textUnmarshalerType) || pointerType.Implements(tomlUnmarshalerType) {
		return true
	}
	if valueType.Kind() == reflect.Map {
		return valueType.Key().Kind() != reflect.String
	}
	return valueType.Kind() != reflect.Struct
}

func buildLeafSettingKey(name string, value reflect.Value) SettingKey {
	key := SettingKey{Name: name}
	if !value.IsValid() {
		return key
	}
	key.IsBoolean = value.Kind() == reflect.Bool
	key.IsAppendable = value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.String
	return key
}
