//go:build !js

// Package browser is what the portal asks of the browser that Vef has no word for. Where
// there is none, as in a test, nothing happens.
package browser

import "errors"

func Copy(string) error        { return nil }
func Download(string)          {}
func Remember(string, string)  {}
func Remembered(string) string { return "" }
func Forget()                  {}
func Spoken(part int) string   { return []string{"es", ""}[part] }
func Holding(bool)             {}
func Reload()                  {}
func Release(string)           {}

func Hold(string) ([]string, error) { return nil, errors.New("this needs a browser") }

func Cut(url string, _, _, _, _ float64) (string, error) { return url, nil }

type Following struct{}

func Follow(string, func(string)) *Following { return &Following{} }
func (*Following) Stop()                     {}
