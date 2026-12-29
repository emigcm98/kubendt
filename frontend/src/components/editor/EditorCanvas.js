import React, { useMemo, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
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
import AnnotationDrawLayer from '../AnnotationDrawLayer';
import AnnotationNode from '../AnnotationNode';
import { DRAW_TOOLS } from '../AnnotationToolbar';
import LinkEdge from '../LinkEdge';
import { ANNOTATION_PREFIX, annotationToNode, annotationZ, isAnnotationId } from '../useLayout';
import { dashOf, strokeOfKind } from '../linkKinds';
import { labelPoints, parallelLinks } from '../graphGeometry';
import { isEmpty, labelOf, moveTo, placeOf, podsOf, typeOf, updateAnnotation } from './draft';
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
// cable is being made, place while replicas are being put and draw while an
// annotation is, and a click means what it asks for. running is the pods the lab
// has already. from is the first end of that cable and offered the link it makes, not in the draft yet. A double click
// on a node starts one. drawing is the kind of annotation the next drag draws,
// writing the note that opens to be written on and shapes what each does.
const EditorCanvas = ({
  draft,
  running,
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
  drawing,
  onDrawTool,
  onDraw,
  writing,
  shapes,
  children,
}) => {
  const { zoomIn, zoomOut, fitView, screenToFlowPosition } = useReactFlow();
  // Fitted when it opens on a draft. On an empty one React Flow would wait for
  // the first node and fit then, moving it from where it was dropped.
  const [fitFirst] = useState(() => !isEmpty(draft));
  // Where the nodes being dragged are, the draft has them once dropped.
  const [dragged, setDragged] = useState({});
  // The place and size of an annotation being resized, the draft has them once
  // let go.
  const [sized, setSized] = useState({});
  const live = useRef({});
  // React Flow hides a node until it measures it, and measures it again if the
  // size is not given back.
  const [measured, setMeasured] = useState({});
  // The mode a press started in. One that leaves a field may change it, and its
  // click is not meant for the new one.
  const pressed = useRef(mode);
  const meant = (act) => (e, node) => {
    if (pressed.current === mode) act(e, node);
  };
  // Where a selection box began, while there is one.
  const boxFrom = useRef(null);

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
      ...draft.annotations.map((a) => {
        const id = ANNOTATION_PREFIX + a.id;
        const selected = selection.ids.includes(id);
        return {
          ...annotationToNode(
            { ...a, ...dragged[id], ...sized[id] },
            { ...shapes, autoEdit: id === writing }
          ),
          selected,
          zIndex: annotationZ(a.z, selected),
          selectable: mode === 'select',
          draggable: mode === 'select' && !a.locked,
        };
      }),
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
            running: running.has(pod.name),
            tip,
          },
        })),
      ...draft.externals.map((e) => ({
        ...common(e.name),
        data: { label: e.name, type: 'external', selected: e.name === from, draft: true, tip },
      })),
    ];
  }, [
    draft,
    running,
    drivers,
    selection.ids,
    dragged,
    sized,
    measured,
    from,
    mode,
    shapes,
    writing,
  ]);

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

  // An annotation being resized, which moves too by its left and its top. Only
  // where it ends is a step of the undo. Each step is painted at once, as the
  // graph of a lab does, or Chrome reports a loop of the resize observer.
  const resize = (changes) => {
    const id = changes[0].id;
    for (const { position, dimensions } of changes) {
      live.current = { ...live.current, ...position, ...dimensions };
    }
    if (changes.every((c) => c.resizing !== false)) {
      flushSync(() => setSized({ [id]: live.current }));
      return;
    }
    const end = Object.entries(live.current).map(([f, v]) => [f, Math.round(v)]);
    live.current = {};
    if (end.length) onChange((d) => updateAnnotation(d, id, Object.fromEntries(end)));
    setSized({});
  };

  // A box picks the annotations that are whole in it, once it is let go. Most
  // are zones around nodes, and a box on those nodes is not about the zone.
  const notBoxed = (c) => !(boxFrom.current && c.selected && isAnnotationId(c.id));
  const endBox = (e) => {
    const from = boxFrom.current;
    boxFrom.current = null;
    if (!from || mode !== 'select') return;
    const to = screenToFlowPosition({ x: e.clientX, y: e.clientY });
    const [left, right] = [from.x, to.x].sort((a, b) => a - b);
    const [top, bottom] = [from.y, to.y].sort((a, b) => a - b);
    const whole = nodes
      .filter(
        (n) =>
          n.type === 'annotation' &&
          n.position.x >= left &&
          n.position.y >= top &&
          n.position.x + n.width <= right &&
          n.position.y + n.height <= bottom
      )
      .map((n) => n.id);
    if (whole.length) onSelect((was) => ({ ...was, ids: [...new Set([...was.ids, ...whole])] }));
  };

  const onNodesChange = (changes) => {
    if (changes.some((c) => c.type === 'dimensions' && c.resizing !== undefined)) {
      resize(changes);
      return;
    }
    const sizes = changes.filter(
      (c) => c.type === 'dimensions' && c.dimensions && !isAnnotationId(c.id)
    );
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
        const ids = reselect(was.ids, changes.filter(notBoxed));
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
          const p = placeOf(draft, n.id);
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
      onPointerDownCapture={() => {
        pressed.current = mode;
        boxFrom.current = null;
      }}
    >
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        onNodesChange={onNodesChange}
        onEdgesChange={onEdgesChange}
        onNodeDragStop={drop}
        // An annotation is the ground of what is put on it.
        onNodeClick={meant((e, node) =>
          node.type === 'annotation' ? mode === 'place' && onGround(e) : onNode(node.id, e)
        )}
        onNodeDoubleClick={(_, node) => node.type !== 'annotation' && onNodeDouble(node.id)}
        onPaneClick={meant(onGround)}
        zoomOnDoubleClick={false}
        panOnDrag={[2]}
        selectionOnDrag={mode === 'select'}
        selectionMode={SelectionMode.Partial}
        onSelectionStart={(e) => {
          boxFrom.current = screenToFlowPosition({ x: e.clientX, y: e.clientY });
        }}
        onSelectionEnd={endBox}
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
        {drawing && <AnnotationDrawLayer kind={drawing} onDraw={onDraw} onDone={() => {}} />}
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
            {DRAW_TOOLS.map(([kind, Icon, title]) => (
              <button
                key={kind}
                type="button"
                className={`graph-control-btn${drawing === kind ? ' graph-control-btn-active' : ''}`}
                title={title}
                aria-pressed={drawing === kind}
                onClick={() => onDrawTool(kind)}
              >
                <Icon className="app-icon" aria-hidden="true" />
              </button>
            ))}
          </div>
        </Panel>
      </ReactFlow>
      {children}
    </div>
  );
};

export default EditorCanvas;
