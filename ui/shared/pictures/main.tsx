/// <reference types="vite/client" />
/**
 * The page the pictures are taken of: `/` lists every scene, `/?scene=<name>`
 * draws one, `&theme=dark` draws it dark. Start it with `npm run pictures:dev`.
 */
import { useEffect } from 'react';
import { createRoot } from 'react-dom/client';
import { catalogue } from './catalogue.js';
import './pictures.css';
import type { Scene } from './scene.js';

function find(selector: string): HTMLElement {
  const element = document.querySelector(selector);
  if (!(element instanceof HTMLElement)) throw new Error(`Nothing matches ${selector}`);
  return element;
}

const nextFrame = () => new Promise((resolve) => requestAnimationFrame(resolve));

async function act({ press = [], focus }: Scene): Promise<void> {
  for (const selector of press) {
    await nextFrame();
    find(selector).click();
  }
  await nextFrame();
  if (focus) find(focus).focus();
  await nextFrame();
  document.documentElement.dataset.drawn = 'true';
}

function Drawn({ scene }: { scene: Scene }) {
  useEffect(() => {
    void act(scene);
  }, [scene]);
  return <main className="p-4">{scene.view}</main>;
}

function List() {
  return (
    <ul className="p-4">
      {[...catalogue.keys()].map((name) => (
        <li key={name}>
          <a href={`?scene=${name}`}>{name}</a> <a href={`?scene=${name}&theme=dark`}>dark</a>
        </li>
      ))}
    </ul>
  );
}

const query = new URLSearchParams(window.location.search);
document.documentElement.classList.toggle('dark', query.get('theme') === 'dark');
const wanted = query.get('scene');
const chosen = wanted === null ? undefined : catalogue.get(wanted);
if (wanted !== null && !chosen) throw new Error(`No scene is called ${wanted}`);
createRoot(find('#root')).render(chosen ? <Drawn scene={chosen} /> : <List />);
