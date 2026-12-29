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

// Following is a stream of events of the server, open while the page is seen: a browser has six
// connections with a server for all its tabs, and one that nobody looks at would keep one of them.
// The server says first how things are, so nothing is missed by coming back.
type Following struct {
	address               string
	source, again         js.Value // what is open, and the timer of the next try
	said                  chan string
	message, failed, seen js.Func
	stopped               chan struct{}
}

// Follow gives to hear the data of each event, one at a time.
func Follow(address string, hear func(string)) *Following {
	f := &Following{address: address, said: make(chan string, 100), stopped: make(chan struct{})}
	f.message = js.FuncOf(func(_ js.Value, args []js.Value) any {
		select {
		case f.said <- args[0].Get("data").String():
		default: // the page is a hundred behind, and is told again in a while
		}
		return nil
	})
	// a connection that is lost the browser opens again, but not one that the server refused
	f.failed = js.FuncOf(func(js.Value, []js.Value) any {
		if f.source.Truthy() && f.source.Get("readyState").Int() == 2 {
			f.close()
			f.again = window.Call("setTimeout", f.seen, 10000)
		}
		return nil
	})
	f.seen = js.FuncOf(func(js.Value, []js.Value) any { f.look(); return nil })
	window.Get("document").Call("addEventListener", "visibilitychange", f.seen)
	f.look()
	go func() {
		for {
			select {
			case text := <-f.said:
				select {
				case <-f.stopped:
					return
				default:
					hear(text)
				}
			case <-f.stopped:
				return
			}
		}
	}()
	return f
}

func (f *Following) look() {
	f.close()
	if window.Get("document").Get("hidden").Bool() {
		return
	}
	f.source = window.Get("EventSource").New(f.address)
	f.source.Set("onmessage", f.message)
	f.source.Set("onerror", f.failed)
}

func (f *Following) close() {
	window.Call("clearTimeout", f.again)
	if f.source.Truthy() {
		f.source.Call("close")
		f.source = js.Undefined()
	}
}

// Stop ends it. Nothing is heard after.
func (f *Following) Stop() {
	f.close()
	window.Get("document").Call("removeEventListener", "visibilitychange", f.seen)
	close(f.stopped)
	f.message.Release()
	f.failed.Release()
	f.seen.Release()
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
