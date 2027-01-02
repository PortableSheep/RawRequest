package scriptexec

import (
	"fmt"
	"path"
	"strings"

	sh "rawrequest/internal/scripthelpers"

	"github.com/dop251/goja"
)

// installModules adds require() for sharing helpers between request files,
// and sendRequest() for a script that needs a request of its own:
//
//	const { sign } = require('./lib/signing.js');
//	const res = sendRequest({ method: 'POST', url: 'https://example.com/token', body: { a: 1 } });
//	setVar('token', res.json.token);
//
// Modules are CommonJS: they assign to module.exports or exports. A path is
// relative to the file that requires it; the first require is relative to
// the .http file.
func installModules(vm *goja.Runtime, deps Dependencies) {
	cache := map[string]goja.Value{}
	loading := map[string]bool{}

	var requireFrom func(dir string) func(goja.FunctionCall) goja.Value
	requireFrom = func(dir string) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			if deps.ReadModule == nil {
				panic(vm.NewGoError(fmt.Errorf("require is not available here")))
			}
			if len(call.Arguments) == 0 {
				panic(vm.NewTypeError("require needs a path"))
			}
			name := strings.ReplaceAll(call.Arguments[0].String(), "\\", "/")
			if !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") {
				panic(vm.NewGoError(fmt.Errorf("require(%q): only files next to your requests can be loaded; start the path with ./ or ../", name)))
			}
			file := path.Join(dir, name)
			if path.Ext(file) == "" {
				file += ".js"
			}
			if exports, ok := cache[file]; ok {
				return exports
			}
			if loading[file] {
				panic(vm.NewGoError(fmt.Errorf("require(%q): this file is already being loaded (a circular require)", name)))
			}
			source, err := deps.ReadModule(file)
			if err != nil {
				panic(vm.NewGoError(fmt.Errorf("require(%q): cannot read %s", name, file)))
			}
			module := vm.NewObject()
			exports := vm.NewObject()
			_ = module.Set("exports", exports)
			var result goja.Value = exports
			if strings.HasSuffix(file, ".json") {
				// Parsed as data, never run: JSON.parse rejects what is not JSON
				// and keeps a "__proto__" key as an ordinary property.
				parse, _ := goja.AssertFunction(vm.Get("JSON").ToObject(vm).Get("parse"))
				parsed, err := parse(goja.Undefined(), vm.ToValue(strings.TrimPrefix(source, "\ufeff")))
				if err != nil {
					panic(vm.NewGoError(fmt.Errorf("require(%q): not valid JSON", name)))
				}
				result = parsed
			} else {
				fn, err := vm.RunScript(file, "(function(module, exports, require){"+source+"\n})")
				if err != nil {
					panic(vm.NewGoError(fmt.Errorf("require(%q): %v", name, err)))
				}
				run, _ := goja.AssertFunction(fn)
				loading[file] = true
				_, err = run(goja.Undefined(), module, exports, vm.ToValue(requireFrom(path.Dir(file))))
				delete(loading, file)
				if err != nil {
					panic(err)
				}
				result = module.Get("exports")
			}
			cache[file] = result
			return result
		}
	}
	_ = vm.Set("require", requireFrom("."))

	_ = vm.Set("sendRequest", func(call goja.FunctionCall) goja.Value {
		if deps.Send == nil {
			panic(vm.NewGoError(fmt.Errorf("sendRequest is not available here")))
		}
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("sendRequest needs a URL or { method, url, headers, body }"))
		}
		request := sh.ToInterfaceMap(call.Arguments[0])
		if request == nil {
			request = map[string]interface{}{"url": call.Arguments[0].String()}
		}
		response, err := deps.Send(request)
		if err != nil {
			panic(vm.NewGoError(fmt.Errorf("sendRequest: %v", err)))
		}
		return vm.ToValue(response)
	})
}
