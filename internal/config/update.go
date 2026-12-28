package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
)

// Update writes only settings changed since the caller's last load. Keep
// unknown properties, sparse bindings and independent edits from other
// viewers. Reject conflicting changes visible when we read the file.
// The read, merge and replacement share a lock with other NV writers.
// Changes by external editors are detected up to the time of our read.
func Update(path string, before, after Config) error {
	if reflect.DeepEqual(before, after) {
		return nil
	}
	return withConfigLock(path, func() error { return update(path, before, after, false) })
}

// UpdateOrCreate writes a complete editable template on first use only.
// The file may have been created independently since this viewer started.
func UpdateOrCreate(path string, before, after Config) error {
	return withConfigLock(path, func() error { return update(path, before, after, true) })
}

func update(path string, before, after Config, template bool) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if template {
			return save(after, path)
		}
		data = []byte("{}")
	} else if err != nil {
		return err
	} else if template && reflect.DeepEqual(before, after) {
		return nil
	}
	current := parse(data)
	if current.HasError {
		return fmt.Errorf("cannot update %s: %s", path, current.Warnings[0])
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return err
	}
	if err := merge(object, reflect.ValueOf(before), reflect.ValueOf(after), reflect.ValueOf(current.Config)); err != nil {
		return err
	}
	updated, err := json.MarshalIndent(object, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, updated)
}

// All settings use explicit JSON names. Recurse into nested options so
// changing a checkbox does not replace an entire group.
func merge(object map[string]json.RawMessage, before, after, current reflect.Value) error {
	for i := 0; i < after.NumField(); i++ {
		from, to, now := before.Field(i), after.Field(i), current.Field(i)
		if reflect.DeepEqual(from.Interface(), to.Interface()) {
			continue
		}
		name, _, _ := strings.Cut(after.Type().Field(i).Tag.Get("json"), ",")
		var key string
		for k := range object {
			if strings.EqualFold(k, name) {
				if key != "" {
					return fmt.Errorf("ambiguous configuration field %q", name)
				}
				key = k
			}
		}
		if key == "" {
			key = name
		}
		value := to.Interface()
		if to.Kind() == reflect.Struct {
			child := make(map[string]json.RawMessage)
			if raw, ok := object[key]; ok && string(raw) != "null" {
				if err := json.Unmarshal(raw, &child); err != nil {
					return err
				}
			}
			if err := merge(child, from, to, now); err != nil {
				return err
			}
			value = child
		} else if !reflect.DeepEqual(now.Interface(), from.Interface()) && !reflect.DeepEqual(now.Interface(), to.Interface()) {
			return fmt.Errorf("setting %q changed on disk, reopen NV before saving", name)
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		object[key] = raw
	}
	return nil
}
