import React, { useEffect, useState } from 'react';
import { useStore } from 'reactflow';
import CustomNode, { NODE_SIZE } from '../CustomNode';

// Whether a point of the window is on the graph and not on a control over it.
export const overGraph = (x, y) => {
  const under = document.elementFromPoint(x, y);
  return (
    !!under?.closest('.editor-canvas .react-flow') && !under.closest('.react-flow__panel, .topbar')
  );
};

// A node as it will look on the graph, under the pointer. at is a point of the
// window.
const Ghost = ({ face, at }) => {
  const zoom = useStore((s) => s.transform[2]);
  return (
    <div
      className="editor-ghost"
      style={{
        left: at.x - NODE_SIZE / 2,
        top: at.y - NODE_SIZE / 2,
        transform: `scale(${zoom})`,
      }}
    >
      <CustomNode data={{ ...face, draft: true }} bare />
    </div>
  );
};

// The ghost of what the next click puts on the graph.
export const PointerGhost = ({ face }) => {
  const [at, setAt] = useState(null);
  useEffect(() => {
    const follow = (e) =>
      setAt(overGraph(e.clientX, e.clientY) ? { x: e.clientX, y: e.clientY } : null);
    window.addEventListener('pointermove', follow);
    return () => window.removeEventListener('pointermove', follow);
  }, []);
  return at && <Ghost face={face} at={at} />;
};

export default Ghost;
