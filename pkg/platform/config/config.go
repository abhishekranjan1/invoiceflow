// Package config fills a settings struct from the environment and fails fast with every problem.
package config

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

var durationType = reflect.TypeOf(time.Duration(0))

// Load fills the struct that dst points to from environment variables named by the `env`
// tag. Tags: `default:"v"` used when the variable is unset or empty, `required:"true"`
// makes an empty value an error, `secret:"true"` hides the value in String and errors.
// Supported types: string, int, bool, time.Duration and comma separated []string. Nested
// exported struct fields are filled too. All problems come back together in one error.
func Load(dst any) error {
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return errors.New("config: Load needs a pointer to a struct")
	}
	var problems []string
	load(v.Elem(), &problems)
	if len(problems) > 0 {
		return errors.New("config: " + strings.Join(problems, "; "))
	}
	return nil
}

func load(v reflect.Value, problems *[]string) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf, fv := t.Field(i), v.Field(i)
		if !sf.IsExported() {
			continue
		}
		name := sf.Tag.Get("env")
		if name == "" {
			if sf.Type.Kind() == reflect.Struct && sf.Type != durationType {
				load(fv, problems)
			}
			continue
		}
		raw := os.Getenv(name)
		if raw == "" {
			raw = sf.Tag.Get("default")
		}
		if raw == "" {
			if sf.Tag.Get("required") == "true" {
				*problems = append(*problems, "missing required setting "+name)
			}
			continue
		}
		if err := set(fv, raw); err != nil {
			// The expected type is named; the value is not, since it may be a secret.
			*problems = append(*problems, fmt.Sprintf("%s: %v", name, err))
		}
	}
}

func set(fv reflect.Value, raw string) error {
	switch {
	case fv.Type() == durationType:
		d, err := time.ParseDuration(raw)
		if err != nil {
			return errors.New("expected a duration such as 5s")
		}
		fv.SetInt(int64(d))
	case fv.Kind() == reflect.String:
		fv.SetString(raw)
	case fv.Kind() == reflect.Int:
		n, err := strconv.Atoi(raw)
		if err != nil {
			return errors.New("expected an int")
		}
		fv.SetInt(int64(n))
	case fv.Kind() == reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.New("expected a bool")
		}
		fv.SetBool(b)
	case fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.String:
		var out []string
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		fv.Set(reflect.ValueOf(out))
	default:
		return fmt.Errorf("unsupported type %s", fv.Type())
	}
	return nil
}

// String renders a settings struct (or pointer to one) as text for logs, showing *** for
// every field tagged secret:"true".
func String(cfg any) string {
	v := reflect.ValueOf(cfg)
	for v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return fmt.Sprintf("%v", cfg)
	}
	var parts []string
	render(v, &parts)
	return strings.Join(parts, " ")
}

func render(v reflect.Value, parts *[]string) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		fv := v.Field(i)
		if sf.Type.Kind() == reflect.Struct && sf.Type != durationType {
			render(fv, parts)
			continue
		}
		val := fmt.Sprintf("%v", fv.Interface())
		if sf.Tag.Get("secret") == "true" {
			val = "***"
		}
		*parts = append(*parts, sf.Name+"="+val)
	}
}
