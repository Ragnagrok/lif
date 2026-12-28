//go:build !js

// Package browser is what the portal asks of the browser that Vef has no word for. Where
// there is none, as in a test, nothing happens.
package browser

func Copy(string) error                           { return nil }
func Download(string)                             {}
func Remember(string, string)                     {}
func Remembered(string) string                    { return "" }
func Forget()                                     {}
func Holding(bool)                                {}
func Square(url string, size int) (string, error) { return url, nil }
