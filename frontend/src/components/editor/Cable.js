import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useStore } from 'reactflow';
import { NODE_SIZE } from '../CustomNode';
import { NO_KIND_TEXT, dashOf, kindText, linkPoints, pathOf, strokeOfKind } from '../linkKinds';

// The cable that leaves a node and follows the pointer. from is the node's
// place on the graph.
export const LooseCable = ({ from }) => {
  const [x, y, zoom] = useStore((s) => s.transform);
  const svg = useRef(null);
  const [to, setTo] = useState(null);
  useEffect(() => {
    const follow = (e) => {
      const box = svg.current.getBoundingClientRect();
      setTo({ x: e.clientX - box.x, y: e.clientY - box.y });
    };
    window.addEventListener('pointermove', follow);
    return () => window.removeEventListener('pointermove', follow);
  }, []);
  const centre = {
    x: (from.x + NODE_SIZE / 2) * zoom + x,
    y: (from.y + NODE_SIZE / 2) * zoom + y,
  };
  // It starts at the edge of the drawing, or it would run over it.
  const length = to ? Math.hypot(to.x - centre.x, to.y - centre.y) : 0;
  const edge = (NODE_SIZE / 2) * zoom;
  return (
    <svg ref={svg} className="editor-cable" aria-hidden="true">
      {length > edge && (
        <path
          d={pathOf([
            {
              x: centre.x + ((to.x - centre.x) * edge) / length,
              y: centre.y + ((to.y - centre.y) * edge) / length,
            },
            to,
          ])}
        />
      )}
    </svg>
  );
};

const GAP = 14;

const Sample = ({ stroke }) => (
  <svg viewBox="0 0 40 16" aria-hidden="true">
    <path d={pathOf(linkPoints({ x: 2, y: 8 }, { x: 38, y: 8 }, stroke))} style={dashOf(stroke)} />
  </svg>
);

// What kind the new link is, beside where its second end was clicked. Enter
// keeps the link and Esc drops it, wherever the focus is. kinds is null where
// the link takes none.
export const LinkOffer = ({ title, kinds, at, onKeep, onDrop }) => {
  const [kind, setKind] = useState('');
  const card = useRef(null);
  const [place, setPlace] = useState(null);
  useLayoutEffect(() => {
    const room = card.current.parentElement.getBoundingClientRect();
    const { width, height } = card.current.getBoundingClientRect();
    const within = (v, size, all) => Math.max(8, Math.min(v, all - size - 8));
    setPlace({
      left: within(at.x - room.x + GAP, width, room.width),
      top: within(at.y - room.y + GAP, height, room.height),
    });
  }, [at]);
  // What is not shown yet takes no focus.
  const shown = !!place;
  useEffect(() => {
    if (shown) card.current.querySelector('input:checked, button[type=submit]').focus();
  }, [shown]);
  useEffect(() => {
    const onKey = (e) => {
      if (e.key !== 'Enter' && e.key !== 'Escape') return;
      if (e.key === 'Enter' && e.target.closest?.('button')) return;
      e.preventDefault();
      if (e.key === 'Enter') onKeep(kind);
      else onDrop();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [kind, onKeep, onDrop]);

  return (
    <form
      ref={card}
      className="editor-offer"
      aria-label="New link"
      style={place || { visibility: 'hidden' }}
      onSubmit={(e) => {
        e.preventDefault();
        onKeep(kind);
      }}
    >
      <h3>{title}</h3>
      {kinds && (
        <div role="radiogroup" aria-label="Kind of link">
          {['', ...kinds.map((k) => k.name)].map((name) => (
            <label key={name}>
              <input
                type="radio"
                name="editor-kind"
                checked={kind === name}
                onChange={() => setKind(name)}
              />
              <Sample stroke={strokeOfKind(kinds, name)} />
              {name ? kindText(kinds, name) : NO_KIND_TEXT}
            </label>
          ))}
        </div>
      )}
      <div className="editor-offer-foot">
        <button type="button" className="dlg-btn dlg-btn-quiet" onClick={onDrop}>
          Cancel <kbd>Esc</kbd>
        </button>
        <button type="submit" className="dlg-btn dlg-btn-primary">
          Link <kbd>Enter</kbd>
        </button>
      </div>
    </form>
  );
};
