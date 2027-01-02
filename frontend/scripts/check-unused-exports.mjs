import { readFileSync } from 'node:fs';
import path from 'node:path';
import ts from 'typescript';

const ROOT = path.resolve(import.meta.dirname, '..');

const CHECKED_PREFIXES = [
  'src/api/',
  'src/lib/',
  'src/modules/',
  'src/design-system/',
  'src/app/',
];

// Files excluded from export-level checks:
// - generated.ts: Go-generated full OpenAPI/DTO mirror (checked separately by Go genapitypes)
// - version.ts: build metadata injected at release time
// - i18n locale bundles: loaded dynamically by i18n runtime
const SKIP_EXPORT_FILES = new Set([
  'src/api/generated.ts',
  'src/version.ts',
  'src/i18n/zh-CN.ts',
  'src/i18n/en-US.ts',
]);

// Barrel entrypoints whose re-exports exist as a curated public surface for a subsystem.
// Individual source files behind the barrel are still checked for real consumer usage.
const BARREL_FILES = new Set([
  'src/design-system/index.ts',
]);

// Justified allowlist for exports consumed outside src/ or only via runtime reflection.
const ALLOWLIST = new Set([]);

function toRel(filePath) {
  return path.relative(ROOT, filePath).replace(/\\/g, '/');
}

function isTestFile(rel) {
  return /\.test\.(ts|tsx)$/.test(rel) || rel.startsWith('src/test/');
}

function isCheckedFile(rel) {
  if (SKIP_EXPORT_FILES.has(rel) || BARREL_FILES.has(rel)) return false;
  if (rel.startsWith('src/i18n/chunks/')) return false;
  return CHECKED_PREFIXES.some(p => rel.startsWith(p));
}

function resolveAlias(checker, sym) {
  if (!sym) return undefined;
  let cur = sym;
  const seen = new Set();
  while ((cur.flags & ts.SymbolFlags.Alias) !== 0 && !seen.has(cur)) {
    seen.add(cur);
    try {
      cur = checker.getAliasedSymbol(cur);
    } catch {
      break;
    }
  }
  return cur;
}

const configPath = path.join(ROOT, 'tsconfig.app.json');
const configFile = ts.readConfigFile(configPath, p => readFileSync(p, 'utf8'));
if (configFile.error) {
  console.error(ts.flattenDiagnosticMessageText(configFile.error.messageText, '\n'));
  process.exit(1);
}
const parsed = ts.parseJsonConfigFileContent(configFile.config, ts.sys, ROOT);
const prodFiles = parsed.fileNames.filter(f => !isTestFile(toRel(f)));

const program = ts.createProgram(prodFiles, parsed.options);
const checker = program.getTypeChecker();

// Track used exports by both:
// 1. "<relPath>:<exportName>" (for direct/re-export module hits)
// 2. target ts.Symbol identity (for imports resolved through barrel files or dynamic import())
const usedByModuleKey = new Set();
const usedTargetSymbols = new Set();
const usedPropertyDecls = new Set();
const usedStringLiterals = new Set();
const wildcardUsedFiles = new Set();

function markSymbolUsed(sym, viaModuleRel, viaExportName) {
  if (viaModuleRel && viaExportName) {
    usedByModuleKey.add(`${viaModuleRel}:${viaExportName}`);
  }
  if (!sym) return;
  usedTargetSymbols.add(sym);
  const resolved = resolveAlias(checker, sym);
  if (resolved) {
    usedTargetSymbols.add(resolved);
    if (resolved.declarations) {
      for (const decl of resolved.declarations) {
        const declRel = toRel(decl.getSourceFile().fileName);
        usedByModuleKey.add(`${declRel}:${resolved.name}`);
      }
    }
  }
}

function resolveModuleSpecifier(sf, specNode) {
  if (!specNode || !ts.isStringLiteral(specNode)) return undefined;
  const res = ts.resolveModuleName(specNode.text, sf.fileName, parsed.options, ts.sys);
  return res.resolvedModule?.resolvedFileName;
}

function isNamespaceWholeValueUse(ident) {
  const parent = ident.parent;
  if (!parent) return true;
  if (ts.isPropertyAccessExpression(parent) && parent.expression === ident) return false;
  if (ts.isQualifiedName(parent) && parent.left === ident) return false;
  if (ts.isImportTypeNode(parent)) return false;
  return true;
}

for (const sf of program.getSourceFiles()) {
  if (sf.isDeclarationFile) continue;
  const rel = toRel(sf.fileName);
  if (rel.startsWith('..') || isTestFile(rel)) continue;

  // Track local namespace bindings (`import * as ns from './mod'`) to detect whole-namespace escapes.
  const namespaceImports = new Map();

  function visit(node) {
    // 1. Static imports (`import { A, B as C }`, `import Def`, `import * as ns`)
    if (ts.isImportDeclaration(node) && node.importClause) {
      const targetFile = resolveModuleSpecifier(sf, node.moduleSpecifier);
      const targetRel = targetFile ? toRel(targetFile) : undefined;
      const clause = node.importClause;

      if (clause.name) {
        const sym = checker.getSymbolAtLocation(clause.name);
        markSymbolUsed(sym, targetRel, 'default');
      }
      if (clause.namedBindings) {
        if (ts.isNamedImports(clause.namedBindings)) {
          for (const spec of clause.namedBindings.elements) {
            const exportedName = spec.propertyName ? spec.propertyName.text : spec.name.text;
            const sym = checker.getSymbolAtLocation(spec.name);
            markSymbolUsed(sym, targetRel, exportedName);
          }
        } else if (ts.isNamespaceImport(clause.namedBindings)) {
          const nsSym = checker.getSymbolAtLocation(clause.namedBindings.name);
          if (nsSym && targetRel) {
            namespaceImports.set(nsSym, targetRel);
          }
        }
      }
    }

    // 2. Dynamic `import('./mod')`
    if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword && node.arguments.length >= 1) {
      const targetFile = resolveModuleSpecifier(sf, node.arguments[0]);
      if (targetFile) {
        const targetRel = toRel(targetFile);
        // If not chained with `.then(...)` or destructured via await, assume default export (e.g. React.lazy(() => import('./Page'))).
        const parent = node.parent;
        const chainedThen = ts.isPropertyAccessExpression(parent) && parent.name.text === 'then';
        const awaitedDestructure = ts.isAwaitExpression(parent) && ts.isVariableDeclaration(parent.parent) && ts.isObjectBindingPattern(parent.parent.name);
        if (!chainedThen && !awaitedDestructure) {
          usedByModuleKey.add(`${targetRel}:default`);
        }
      }
    }

    // 3. Property accesses: catches dynamic import `m.Component`, `ns.helper`, `ENDPOINTS.foo`, `queryKeys.x.y`
    if (ts.isPropertyAccessExpression(node)) {
      const propSym = checker.getSymbolAtLocation(node.name);
      if (propSym) {
        if (propSym.valueDeclaration) usedPropertyDecls.add(propSym.valueDeclaration);
        if (propSym.declarations) {
          for (const d of propSym.declarations) usedPropertyDecls.add(d);
        }
        const ownerType = checker.getTypeAtLocation(node.expression);
        const ownerSym = ownerType.getSymbol();
        if (ownerSym && (ownerSym.flags & ts.SymbolFlags.ValueModule) !== 0) {
          const ownerDeclFile = ownerSym.valueDeclaration?.getSourceFile()?.fileName;
          markSymbolUsed(propSym, ownerDeclFile ? toRel(ownerDeclFile) : undefined, node.name.text);
        } else {
          markSymbolUsed(propSym);
        }
      }
    }

    // 4. Object destructuring (`const { Foo } = await import('./mod')`, `const { a } = ENDPOINTS`)
    if (ts.isBindingElement(node) && ts.isObjectBindingPattern(node.parent)) {
      const keyNode = node.propertyName ?? node.name;
      if (ts.isIdentifier(keyNode)) {
        const parentType = checker.getTypeAtLocation(node.parent);
        const propSym = parentType.getProperty(keyNode.text);
        if (propSym) {
          if (propSym.valueDeclaration) usedPropertyDecls.add(propSym.valueDeclaration);
          if (propSym.declarations) {
            for (const d of propSym.declarations) usedPropertyDecls.add(d);
          }
          markSymbolUsed(propSym);
        }
      }
    }

    // 4b. String literals outside endpoints.ts (tracks EndpointKey references like `apiRequest('campaignsList')`)
    if (rel !== 'src/api/endpoints.ts' && (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node))) {
      usedStringLiterals.add(node.text);
    }

    // 5. Type references like `ns.SomeType` or `import('./mod').SomeType`
    if (ts.isQualifiedName(node)) {
      const sym = checker.getSymbolAtLocation(node.right);
      if (sym) markSymbolUsed(sym);
    }
    if (ts.isImportTypeNode(node) && node.qualifier) {
      const sym = checker.getSymbolAtLocation(node.qualifier);
      if (sym) markSymbolUsed(sym);
    }

    // 6. Whole-namespace object escape (`Object.values(ns)` etc.)
    if (ts.isIdentifier(node) && namespaceImports.size > 0) {
      const parent = node.parent;
      if (!ts.isNamespaceImport(parent) && isNamespaceWholeValueUse(node)) {
        const sym = checker.getSymbolAtLocation(node);
        if (sym && namespaceImports.has(sym)) {
          wildcardUsedFiles.add(namespaceImports.get(sym));
        }
      }
    }

    ts.forEachChild(node, visit);
  }

  visit(sf);
}

// Check vite.config.ts for any static imports from src/
try {
  const vitePath = path.join(ROOT, 'vite.config.ts');
  const viteSf = ts.createSourceFile(vitePath, readFileSync(vitePath, 'utf8'), ts.ScriptTarget.Latest, true);
  ts.forEachChild(viteSf, node => {
    if (!ts.isImportDeclaration(node) || !node.importClause) return;
    const targetFile = resolveModuleSpecifier(viteSf, node.moduleSpecifier);
    if (!targetFile) return;
    const targetRel = toRel(targetFile);
    if (node.importClause.name) usedByModuleKey.add(`${targetRel}:default`);
    if (node.importClause.namedBindings && ts.isNamedImports(node.importClause.namedBindings)) {
      for (const spec of node.importClause.namedBindings.elements) {
        usedByModuleKey.add(`${targetRel}:${spec.propertyName?.text ?? spec.name.text}`);
      }
    }
  });
} catch {
  // vite.config.ts optional
}

// Helper: check if an export of a module is used in another file.
const deadExports = [];
let checkedFileCount = 0;

for (const sf of program.getSourceFiles()) {
  if (sf.isDeclarationFile) continue;
  const rel = toRel(sf.fileName);
  if (!isCheckedFile(rel)) continue;
  checkedFileCount += 1;

  if (wildcardUsedFiles.has(rel)) continue;

  const modSym = checker.getSymbolAtLocation(sf);
  if (!modSym) continue;

  for (const expSym of checker.getExportsOfModule(modSym)) {
    const name = expSym.name;
    const key = `${rel}:${name}`;
    if (ALLOWLIST.has(key)) continue;

    // Direct match by module+export name
    if (usedByModuleKey.has(key)) continue;
    // Match by symbol identity (e.g., imported via design-system/index.ts barrel or dynamic import())
    const resolved = resolveAlias(checker, expSym);
    if (usedTargetSymbols.has(expSym) || (resolved && usedTargetSymbols.has(resolved))) continue;

    deadExports.push(key);
  }
}

// Check registry object leaves: ENDPOINTS (src/api/endpoints.ts) & queryKeys (src/api/queryKeys.ts)
const deadEndpoints = [];
const deadQueryKeys = [];

function checkObjectLiteralLeaves(sf, exportName, outList) {
  let count = 0;
  for (const stmt of sf.statements) {
    if (!ts.isVariableStatement(stmt)) continue;
    for (const decl of stmt.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name) || decl.name.text !== exportName || !decl.initializer) continue;
      let init = decl.initializer;
      while (ts.isAsExpression(init) || ts.isSatisfiesExpression(init) || ts.isParenthesizedExpression(init)) {
        init = init.expression;
      }
      if (!ts.isObjectLiteralExpression(init)) continue;

      function walkObj(objLit, prefix, depth) {
        for (const prop of objLit.properties) {
          if (!ts.isPropertyAssignment(prop) || !ts.isIdentifier(prop.name)) continue;
          const propName = prop.name.text;
          const fullKey = prefix ? `${prefix}.${propName}` : propName;
          let val = prop.initializer;
          while (ts.isAsExpression(val) || ts.isSatisfiesExpression(val) || ts.isParenthesizedExpression(val)) {
            val = val.expression;
          }
          const isNestedGroup = exportName === 'queryKeys' && ts.isObjectLiteralExpression(val);
          if (isNestedGroup) {
            walkObj(val, fullKey, depth + 1);
          } else {
            count += 1;
            if (exportName === 'ENDPOINTS') {
              if (!usedPropertyDecls.has(prop) && !usedStringLiterals.has(propName)) {
                outList.push(fullKey);
              }
            } else if (!usedPropertyDecls.has(prop)) {
              outList.push(fullKey);
            }
          }
        }
      }

      walkObj(init, '', 0);
    }
  }
  return count;
}

const endpointsSf = program.getSourceFile(path.join(ROOT, 'src/api/endpoints.ts'));
const endpointCount = endpointsSf ? checkObjectLiteralLeaves(endpointsSf, 'ENDPOINTS', deadEndpoints) : 0;
const queryKeysSf = program.getSourceFile(path.join(ROOT, 'src/api/queryKeys.ts'));
const queryKeyCount = queryKeysSf ? checkObjectLiteralLeaves(queryKeysSf, 'queryKeys', deadQueryKeys) : 0;

let failed = false;
if (deadExports.length > 0) {
  failed = true;
  console.error(`Unused exports detected (${deadExports.length}):`);
  for (const item of deadExports.sort()) console.error(`  - ${item}`);
}
if (deadEndpoints.length > 0) {
  failed = true;
  console.error(`Unused ENDPOINTS entries in src/api/endpoints.ts (${deadEndpoints.length}):`);
  for (const item of deadEndpoints.sort()) console.error(`  - ENDPOINTS.${item}`);
}
if (deadQueryKeys.length > 0) {
  failed = true;
  console.error(`Unused queryKeys entries in src/api/queryKeys.ts (${deadQueryKeys.length}):`);
  for (const item of deadQueryKeys.sort()) console.error(`  - queryKeys.${item}`);
}
if (failed) {
  process.exit(1);
}

console.log(`check-unused-exports (TS Compiler API): OK (${checkedFileCount} files, ${endpointCount} endpoints, ${queryKeyCount} queryKeys, 0 dead)`);
