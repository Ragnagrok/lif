//go:build js

// Package browser is what the portal asks of the browser that Vef has no word for.
package browser

import (
	"errors"
	"fmt"
	"syscall/js"
)

var window = js.Global()

// Copy puts a text where Ctrl+V takes it from.
func Copy(text string) error {
	_, err := await(window.Get("navigator").Get("clipboard").Call("writeText", text))
	return err
}

// Download goes to an address of a file, which the page does not leave for.
func Download(address string) {
	a := window.Get("document").Call("createElement", "a")
	a.Set("href", address)
	a.Set("download", "")
	window.Get("document").Get("body").Call("appendChild", a)
	a.Call("click")
	a.Call("remove")
}

// Remember keeps something while this tab is open, and Remembered is it, or "".
func Remember(key, text string) { window.Get("sessionStorage").Call("setItem", key, text) }

func Remembered(key string) string {
	if v := window.Get("sessionStorage").Call("getItem", key); v.Type() == js.TypeString {
		return v.String()
	}
	return ""
}

func Forget() { window.Get("sessionStorage").Call("clear") }

var stay = js.FuncOf(func(_ js.Value, args []js.Value) any { args[0].Call("preventDefault"); return "" })

// Holding is whether leaving the page would lose something: the browser asks before.
func Holding(yes bool) {
	if !yes {
		window.Set("onbeforeunload", js.Null())
		return
	}
	window.Set("onbeforeunload", stay)
}

// Spoken is what idioma.js left before the page started: 0 is the name of its language and 1
// what it says in it. Without it the page is in the language it is written in.
func Spoken(part int) string {
	if words := window.Get("words"); words.Type() == js.TypeObject {
		return words.Index(part).String()
	}
	return []string{"es", ""}[part]
}

// Reload is to begin again, as when the language is another.
func Reload() { window.Get("location").Call("reload") }

// Whereabouts is the latitude and longitude of whoever looks. The browser asks them first,
// and what is wrong is a word that the page explains: denied, never or unknown.
func Whereabouts() (string, error) {
	type end struct {
		at  string
		err error
	}
	ended := make(chan end, 1)
	yes := js.FuncOf(func(_ js.Value, args []js.Value) any {
		at := args[0].Get("coords")
		ended <- end{at: fmt.Sprintf("%.5f,%.5f", at.Get("latitude").Float(), at.Get("longitude").Float())}
		return nil
	})
	no := js.FuncOf(func(_ js.Value, args []js.Value) any {
		why := "unknown"
		if args[0].Get("code").Int() == 1 {
			why = "denied"
		}
		ended <- end{err: errors.New(why)}
		return nil
	})
	defer yes.Release()
	defer no.Release()
	place := window.Get("navigator").Get("geolocation")
	if place.IsUndefined() {
		return "", errors.New("never")
	}
	place.Call("getCurrentPosition", yes, no, map[string]any{"timeout": 20000, "maximumAge": 300000})
	e := <-ended
	return e.at, e.err
}

func await(promise js.Value) (js.Value, error) {
	type end struct {
		value js.Value
		err   error
	}
	ended := make(chan end, 1)
	first := func(args []js.Value) js.Value {
		if len(args) == 0 {
			return js.Undefined()
		}
		return args[0]
	}
	var yes, no js.Func
	yes = js.FuncOf(func(_ js.Value, args []js.Value) any { ended <- end{value: first(args)}; return nil })
	no = js.FuncOf(func(_ js.Value, args []js.Value) any {
		ended <- end{err: errors.New(first(args).Call("toString").String())}
		return nil
	})
	defer yes.Release()
	defer no.Release()
	promise.Call("then", yes, no)
	e := <-ended
	return e.value, e.err
}
