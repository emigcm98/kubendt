import React, { useMemo, useRef, useState } from 'react';
import {
  Background,
  EdgeLabelRenderer,
  Panel,
  ReactFlow,
  SelectionMode,
  useReactFlow,
} from 'reactflow';
import 'reactflow/dist/style.css';
import CustomNode, { NODE_SIZE } from '../CustomNode';
import AnnotationNode from '../AnnotationNode';
import LinkEdge from '../LinkEdge';
import { annotationToNode } from '../useLayout';
import { dashOf, strokeOfKind } from '../linkKinds';
import { labelPoints, parallelLinks } from '../graphGeometry';
import { labelOf, moveTo, podsOf, typeOf } from './draft';
import { ReactComponent as PlusIcon } from '../../assets/images/icons/plus.svg';
import { ReactComponent as MinusIcon } from '../../assets/images/icons/minus.svg';
import { ReactComponent as MaximizeIcon } from '../../assets/images/icons/maximize.svg';
import { ReactComponent as LinkIcon } from '../../assets/images/icons/link.svg';
import '../InnerGraph.css';

const nodeTypes = { custom: CustomNode, annotation: AnnotationNode };
const edgeTypes = { link: LinkEdge };
const MULTI_SELECT_KEYS = ['Shift', 'Control', 'Meta'];
const FIT = { padding: 0.25, maxZoom: 1.5 };
// A node dropped less than this from where it was did not move.
const STILL = 2;

const CURSOR = { link: ' editor-linking', place: ' editor-placing' };

// A name on a cable, centred on its point.
const Label = ({ at, className, children, ...rest }) => (
  <div
    className={className}
    style={{
      transform: `translate(-50%, -50%) translate(${at.x}px, ${at.y}px)`,
      fontSize: `${NODE_SIZE / 10}px`,
    }}
    {...rest}
  >
    {children}
  </div>
);

// Adds or takes away what React Flow says was picked or let go.
const reselect = (ids, changes) => {
  const next = new Set(ids);
  let moved = false;
  for (const c of changes) {
    if (c.type !== 'select' || next.has(c.id) === c.selected) continue;
    moved = true;
    if (c.selected) next.add(c.id);
    else next.delete(c.id);
  }
  return moved ? [...next] : ids;
};

// The draft drawn like a lab is, with the same gestures: drag to move, a box or
// Shift to pick several, the right button to pan. mode is select, link while a
// cable is being made and place while replicas are being put, and a click means
// what it asks for. from is the first end of that cable and offered the link it
// makes, not in the draft yet. A double click on a node starts one.
const EditorCanvas = ({
  draft,
  drivers,
  kinds,
  selection,
  onSelect,
  onChange,
  mode,
  from,
  offered,
  onNode,
  onNodeDouble,
  onGround,
  onLinkTool,
  children,
}) => {
  const { zoomIn, zoomOut, fitView } = useReactFlow();
  // Fitted when it opens on a draft. On an empty one React Flow would wait for
  // the first node and fit then, moving it from where it was dropped.
  const [fitFirst] = useState(() => draft.nodes.length > 0);
  // Where the nodes being dragged are, the draft has them once dropped.
  const [dragged, setDragged] = useState({});
  // React Flow hides a node until it measures it, and measures it again if the
  // size is not given back.
  const [measured, setMeasured] = useState({});
  // The mode a press started in. One that leaves a field may change it, and its
  // click is not meant for the new one.
  const pressed = useRef(mode);
  const meant = (act) => (e, node) => {
    if (pressed.current === mode) act(e, node);
  };

  const nodes = useMemo(() => {
    const common = (id) => ({
      id,
      type: 'custom',
      position: dragged[id] || draft.positions[id] || { x: 0, y: 0 },
      selected: selection.ids.includes(id),
      ...measured[id],
    });
    const tip = mode === 'select' ? 'Double click to link it to another' : undefined;
    return [
      ...draft.annotations.map((a) => ({
        ...annotationToNode({ ...a, locked: true }),
        selectable: false,
      })),
      ...podsOf(draft)
        .filter((pod) => draft.positions[pod.name])
        .map((pod) => ({
          ...common(pod.name),
          data: {
            label: labelOf(pod),
            type: typeOf(drivers, pod.node),
            icon: pod.node.icon,
            selected: pod.name === from,
            draft: true,
            tip,
          },
        })),
      ...draft.externals.map((e) => ({
        ...common(e.name),
        data: { label: e.name, type: 'external', selected: e.name === from, draft: true, tip },
      })),
    ];
  }, [draft, drivers, selection.ids, dragged, measured, from, mode]);

  const links = useMemo(
    () => (offered ? [...draft.links, offered] : draft.links),
    [draft.links, offered]
  );
  const edges = useMemo(() => {
    const beside = parallelLinks(links.map((l) => ({ src: l.node, dst: l.peerNode })));
    return links.map((l, i) => {
      const stroke = strokeOfKind(kinds, l.kind);
      const picked = l === offered || selection.links.includes(l.key);
      const touched = selection.ids.includes(l.node) || selection.ids.includes(l.peerNode);
      return {
        id: l.key,
        source: l.node,
        target: l.peerNode,
        sourceHandle: 'center',
        targetHandle: 'center',
        type: 'link',
        interactionWidth: 18,
        selected: picked,
        data: { ...beside[i], stroke, linkName: l.name },
        style: {
          ...dashOf(stroke),
          strokeLinejoin: 'round',
          stroke: picked || touched ? 'var(--graph-edge-selected)' : 'var(--graph-edge)',
          strokeWidth: picked ? 2.4 : 1.4,
        },
      };
    });
  }, [links, offered, kinds, selection]);

  const onNodesChange = (changes) => {
    const sizes = changes.filter((c) => c.type === 'dimensions' && c.dimensions);
    if (sizes.length) {
      setMeasured((was) => ({
        ...was,
        ...Object.fromEntries(sizes.map((c) => [c.id, c.dimensions])),
      }));
    }
    const moves = changes.filter((c) => c.type === 'position' && c.position);
    if (moves.length) {
      setDragged((was) => ({
        ...was,
        ...Object.fromEntries(moves.map((c) => [c.id, c.position])),
      }));
    }
    if (mode === 'select') {
      onSelect((was) => {
        const ids = reselect(was.ids, changes);
        return ids === was.ids ? was : { ...was, ids };
      });
    }
  };
  const onEdgesChange = (changes) => {
    if (mode !== 'select') return;
    onSelect((was) => {
      const now = reselect(was.links, changes);
      return now === was.links ? was : { ...was, links: now };
    });
  };

  const drop = (_, node, group) => {
    const moved = Object.fromEntries(
      (group?.length ? group : [node])
        .filter((n) => {
          const p = draft.positions[n.id];
          return !p || Math.hypot(n.position.x - p.x, n.position.y - p.y) >= STILL;
        })
        .map((n) => [n.id, n.position])
    );
    setDragged({});
    if (Object.keys(moved).length) onChange((d) => moveTo(d, moved));
  };

  const at = Object.fromEntries(nodes.map((n) => [n.id, n]));

  return (
    <div
      className={`graph-container editor-canvas${CURSOR[mode] || ''}`}
      onPointerDownCapture={() => (pressed.current = mode)}
    >
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        onNodesChange={onNodesChange}
        onEdgesChange={onEdgesChange}
        onNodeDragStop={drop}
        onNodeClick={meant((e, node) => node.type !== 'annotation' && onNode(node.id, e))}
        onNodeDoubleClick={(_, node) => node.type !== 'annotation' && onNodeDouble(node.id)}
        onPaneClick={meant(onGround)}
        zoomOnDoubleClick={false}
        panOnDrag={[2]}
        selectionOnDrag={mode === 'select'}
        selectionMode={SelectionMode.Partial}
        multiSelectionKeyCode={MULTI_SELECT_KEYS}
        deleteKeyCode={null}
        nodesDraggable={mode === 'select'}
        nodesConnectable={false}
        elementsSelectable={mode === 'select'}
        minZoom={0.4}
        maxZoom={3.5}
        fitView={fitFirst}
        fitViewOptions={FIT}
        proOptions={{ hideAttribution: true }}
        onPaneContextMenu={(e) => e.preventDefault()}
        onNodeContextMenu={(e) => e.preventDefault()}
      >
        <Background gap={12} size={1} />
        <EdgeLabelRenderer>
          {links.map((l, i) => {
            const [source, target] = [at[l.node], at[l.peerNode]];
            if (!source || !target) return null;
            const points = labelPoints(source, target, edges[i]?.data);
            const pick = () => mode === 'select' && onSelect({ ids: [], links: [l.key] });
            return (
              <React.Fragment key={l.key}>
                {source.data.type !== 'external' && (
                  <Label at={points.source} className="edge-label" onClick={pick}>
                    {l.localIntf}
                  </Label>
                )}
                {target.data.type !== 'external' && (
                  <Label at={points.target} className="edge-label" onClick={pick}>
                    {l.peerIntf}
                  </Label>
                )}
                {l.name && (
                  <Label at={points.middle} className="link-name-label">
                    {l.name}
                  </Label>
                )}
              </React.Fragment>
            );
          })}
        </EdgeLabelRenderer>
        <Panel position="bottom-left" className="graph-controls-stack">
          <div className="graph-controls">
            {[
              ['Zoom in', PlusIcon, () => zoomIn({ duration: 150 })],
              ['Zoom out', MinusIcon, () => zoomOut({ duration: 150 })],
              ['Fit view', MaximizeIcon, () => fitView({ ...FIT, duration: 400 })],
            ].map(([title, Icon, act]) => (
              <button
                key={title}
                type="button"
                className="graph-control-btn"
                title={title}
                onClick={act}
              >
                <Icon className="app-icon" aria-hidden="true" />
              </button>
            ))}
          </div>
          <div className="graph-controls graph-tools">
            <button
              type="button"
              className={`graph-control-btn${mode === 'link' ? ' graph-control-btn-active' : ''}`}
              title="Link two nodes (L, or double click the first)"
              aria-pressed={mode === 'link'}
              onClick={onLinkTool}
            >
              <LinkIcon className="app-icon" aria-hidden="true" />
            </button>
          </div>
        </Panel>
      </ReactFlow>
      {children}
    </div>
  );
};

export default EditorCanvas;
