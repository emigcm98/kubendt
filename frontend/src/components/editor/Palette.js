import React, { useEffect, useRef, useState } from 'react';
import { iconOf } from '../nodeIcons';
import { EXTERNAL } from './draft';
import { driverLabel } from './names';
import Ghost, { overGraph } from './Ghost';

const GROUPS = [
  ['router', 'Routers'],
  ['switch', 'Switches'],
  ['host', 'Hosts'],
];
// A press that moves less than this is a click.
const STILL = 4;

const Item = ({ label, title, type, onAdd, onGrab }) => {
  // A drag let go over its own button ends in a click, which adds nothing.
  const dragged = useRef(false);
  return (
    <button
      type="button"
      className="editor-palette-item"
      title={title}
      onPointerDown={(e) => {
        if (e.button === 0) onGrab(e, (now) => (dragged.current = now));
      }}
      onClick={() => !dragged.current && onAdd()}
    >
      <img src={iconOf({ type }).src} alt="" draggable={false} />
      <span>{label}</span>
    </button>
  );
};

// What can be put on the lab, a node of each driver by its kind. Dragged to a
// spot, or clicked to land on a free one. faceOf is how one will look there,
// outside whether the namespace may link to the external network.
const Palette = ({ drivers, outside, faceOf, onAdd, onDrop }) => {
  // What is being dragged, its face and where the pointer is.
  const [held, setHeld] = useState(null);
  const stop = useRef(null);
  useEffect(() => () => stop.current?.(), []);

  const grab = (what) => (down, onDragged) => {
    let face = null;
    const move = (e) => {
      if (!face) {
        if (Math.hypot(e.clientX - down.clientX, e.clientY - down.clientY) < STILL) return;
        face = faceOf(what);
        onDragged(true);
      }
      setHeld({ face, at: { x: e.clientX, y: e.clientY } });
    };
    const end = () => {
      if (face) setTimeout(() => onDragged(false));
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', end);
      window.removeEventListener('keydown', key, true);
      stop.current = null;
      setHeld(null);
    };
    const up = (e) => {
      end();
      if (face && overGraph(e.clientX, e.clientY)) onDrop(what, { x: e.clientX, y: e.clientY });
    };
    const key = (e) => {
      if (e.key !== 'Escape') return;
      e.stopPropagation();
      end();
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', end);
    window.addEventListener('keydown', key, true);
    stop.current = end;
  };

  return (
    <aside className="editor-palette" aria-label="Nodes to add">
      {GROUPS.map(([type, title]) => (
        <section key={type}>
          <h3>{title}</h3>
          {drivers
            .filter((d) => d.type === type)
            .map((d) => (
              <Item
                key={d.name}
                type={type}
                label={driverLabel(d.name)}
                title={[d.name, d.knownImages?.[0]].filter(Boolean).join(', ')}
                onAdd={() => onAdd(d.name)}
                onGrab={grab(d.name)}
              />
            ))}
        </section>
      ))}
      {outside && (
        <section>
          <h3>Outside</h3>
          <Item
            type={EXTERNAL}
            label="External network"
            title="A network outside the lab, through an interface of the worker"
            onAdd={() => onAdd(EXTERNAL)}
            onGrab={grab(EXTERNAL)}
          />
        </section>
      )}
      {held && <Ghost {...held} />}
    </aside>
  );
};

export default Palette;
