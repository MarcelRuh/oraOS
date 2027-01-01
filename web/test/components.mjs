import { existsSync, readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import ts from 'typescript'

const compilerOptions = { target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.ReactJSX }

// Vite löst Importe ohne Endung auf und übersetzt JSX, Node nicht.
export function registerComponents(stubs = {}) {
  registerHooks({
    resolve(name, context, next) {
      if (!name.startsWith('.') || !/\.tsx?$/.test(context.parentURL ?? '')) return next(name, context)
      if (name.endsWith('.svg')) return next(name, context)
      return next(name + (existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'), context)
    },
    load(url, context, next) {
      // SVG-Importe liefern wie bei Vite eine URL. Fehlende Dateien fallen beim Auflösen auf.
      if (url.endsWith('.svg')) return { format: 'module', source: 'export default ' + JSON.stringify(url), shortCircuit: true }
      const stub = Object.keys(stubs).find((path) => url.endsWith(path))
      if (!stub && !url.endsWith('.tsx')) return next(url, context)
      const source = stub ? stubs[stub] : ts.transpileModule(readFileSync(new URL(url), 'utf8'), { compilerOptions }).outputText
      return { format: 'module', source, shortCircuit: true }
    },
  })
}
