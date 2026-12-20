// Runs the React Compiler over tsc's output, then the automatic JSX transform,
// as ui-shared's build does. A product compiles its own source but never
// node_modules, so plain tsc output renders DeviceSymbolNode and the tier-band
// hook without the memoisation the compiler adds. tsconfig.build.json
// preserves JSX because the compiler reads a ref passed to an element as safe
// and one passed to jsx() as a render-time read. Target 19 needs no runtime
// package; the options match the products' reactCompilerPreset.
import { readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { transformSync } from '@babel/core';

const dist = 'dist';

for (const name of readdirSync(dist, { recursive: true, encoding: 'utf8' })) {
  if (!/\.jsx?$/.test(name)) continue;
  const file = join(dist, name);
  const result = transformSync(readFileSync(file, 'utf8'), {
    filename: file,
    babelrc: false,
    configFile: false,
    plugins: [
      ['babel-plugin-react-compiler', { target: '19' }],
      ['@babel/plugin-transform-react-jsx', { runtime: 'automatic' }],
    ],
  });
  if (!result?.code) throw new Error(`React Compiler produced no output for ${file}`);
  writeFileSync(file.replace(/\.jsx$/, '.js'), `${result.code}\n`);
  if (file.endsWith('.jsx')) rmSync(file);
}
