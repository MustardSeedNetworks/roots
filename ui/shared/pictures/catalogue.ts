import type { Scene, Scenes } from './scene.js';

const files = import.meta.glob<{ scenes: Scenes }>('./scenes/*.tsx', { eager: true });

function collect(): ReadonlyMap<string, Scene> {
  const all = new Map<string, Scene>();
  for (const { scenes } of Object.values(files)) {
    for (const [name, scene] of Object.entries(scenes)) {
      if (all.has(name)) throw new Error(`Two pictures are called ${name}`);
      all.set(name, scene);
    }
  }
  return all;
}

export const catalogue = collect();
