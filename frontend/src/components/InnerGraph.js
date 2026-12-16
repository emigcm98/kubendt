import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { interfaceAddresses } from './addresses';
import {
  ReactFlow,
  Panel,
  Background,
  EdgeLabelRenderer,
  SelectionMode,
  useReactFlow,
  useStoreApi,
} from 'reactflow';
import { paintGraph, loadIcons, loadIconInsets, readTokens } from './graphPicture';
import { dashOf, dashPeriod, kindText, legendEntries, strokeOfKind } from './linkKinds';
import { iconOf, labelRadii } from './nodeIcons';
import LinkEdge from './LinkEdge';
import AnnotationNode from './AnnotationNode';
import AnnotationToolbar from './AnnotationToolbar';
import AnnotationDrawLayer from './AnnotationDrawLayer';
import { isAnnotationId } from './useLayout';
import 'reactflow/dist/style.css';
import MiniMapOverlay from './MiniMapOverlay.js';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import ContextMenu from './ContextMenu.js';
import { preferredShellMode } from './shellModes';
import EdgeContextMenu from './EdgeContextMenu.js';
import InterfaceContextMenu from './InterfaceContextMenu.js';
import './InnerGraph.css';
import { API_BASE_URL } from '../config';
import { edgeOfLeg, edgeShift } from './traceLegs';
import { ReactComponent as PacketEnvelope } from '../assets/images/icons/trace-packet.svg';
import { ReactComponent as PacketDrop } from '../assets/images/icons/trace-drop.svg';
import { ReactComponent as PacketCheck } from '../assets/images/icons/trace-check.svg';
import { ReactComponent as PlusIcon } from '../assets/images/icons/plus.svg';
import { ReactComponent as MinusIcon } from '../assets/images/icons/minus.svg';
import { ReactComponent as MaximizeIcon } from '../assets/images/icons/maximize.svg';
import { ReactComponent as LockIcon } from '../assets/images/icons/lock.svg';
import { ReactComponent as UnlockIcon } from '../assets/images/icons/unlock.svg';
import { ReactComponent as MagnetIcon } from '../assets/images/icons/magnet.svg';

import CustomNode, { NODE_SIZE } from './CustomNode';
import { configureOutcome } from './configureOutcome';
// Keys that add to the selection with a click. Module level on purpose: React
// Flow re-registers its key listeners whenever this prop changes identity and
// a Shift release that lands mid re-render gets lost, leaving multi-select on.
const MULTI_SELECT_KEYS = ['Shift', 'Control', 'Meta'];
const GRAPH_MIN_ZOOM = 0.4;
const GRAPH_MAX_ZOOM = 3.5;

const nodeTypes = { custom: CustomNode, annotation: AnnotationNode };
const edgeTypes = { link: LinkEdge };

const EdgeLabel = ({ x, y, intfName, status, loading, dimmed, onClick, onHover, onRightClick }) => {
  const ref = useRef(null);
  const [size, setSize] = useState({ width: 0, height: 0 });

  useLayoutEffect(() => {
    if (ref.current && ref.current.offsetWidth && ref.current.offsetHeight) {
      setSize({
        width: ref.current.offsetWidth,
        height: ref.current.offsetHeight,
      });
    }
  }, [intfName, loading]);

  const borderColor = loading
    ? 'var(--text-muted)'
    : status === true
      ? 'var(--success-accent)'
      : status === false
        ? 'var(--danger)'
        : 'var(--border)';

  return (
    <div
      ref={ref}
      className={`edge-label${loading ? ' edge-label-loading' : ''}${dimmed ? ' edge-label-dimmed' : ''}`}
      style={{
        transform: `translate(${x - size.width / 2}px, ${y - size.height / 2}px)`,
        fontSize: `${NODE_SIZE / 10}px`,
        border: `1.5px solid ${borderColor}`,
      }}
      onMouseEnter={onHover}
      onMouseLeave={() => onHover(null)}
      onDoubleClick={onClick}
      onContextMenu={(e) => {
        e.preventDefault();
        e.stopPropagation();
        onRightClick && onRightClick(e);
      }}
    >
      {intfName}
      {loading && <span className="edge-label-spinner" />}
    </div>
  );
};

/** Centred badge shown in the middle of a link when a `name` is defined for that link. */
const LinkNameLabel = ({ x, y, name, dimmed }) => {
  const ref = useRef(null);
  const [size, setSize] = useState({ width: 0, height: 0 });

  useLayoutEffect(() => {
    if (ref.current && ref.current.offsetWidth && ref.current.offsetHeight) {
      setSize({
        width: ref.current.offsetWidth,
        height: ref.current.offsetHeight,
      });
    }
  }, [name]);

  return (
    <div
      ref={ref}
      className={`link-name-label${dimmed ? ' link-name-label-dimmed' : ''}`}
      style={{
        transform: `translate(${x - size.width / 2}px, ${y - size.height / 2}px)`,
        fontSize: `${NODE_SIZE / 9}px`,
      }}
    >
      {name}
    </div>
  );
};

// How far an interface label sits from the node center comes from its icon
// (labelRadii in nodeIcons.js): a radius for up/down links and one for
// left/right, with a downward nudge scaled by how vertical the link is.
const LABEL_STAGGER = NODE_SIZE * 0.45; // a bundle's alternate labels sit this much further along

// --- Auto-fit tuning (single place for both the auto-fit and the fit button) ---
// FIT_PADDING is a FRACTION of the viewport (0.25 = 25% margin), not pixels;
// higher = more zoomed out. FIT_DURATION is the glide in ms. FIT_DEBOUNCE_MS is
// how long to wait for the topology to settle before fitting.
const FIT_PADDING = 0.25;
const FIT_DURATION = 800;
const FIT_DEBOUNCE_MS = 400;

// How far the mouse may travel between press and release and still be a
// click, the same as a node's drag threshold.
const CLICK_TRAVEL = 8;

const InnerGraph = ({
  namespace,
  nodes,
  edges,
  onNodesChange,
  onEdgesChange,
  selectedNodeInfo,
  setSelectedNodeInfo,
  selectedLink,
  setSelectedLink,
  onDeselect,
  handleNodesChange,
  onNodeDropRelax,
  onAddAnnotation,
  onDeleteAnnotations,
  onAddLink,
  exportImageRef,
  hoveredInfo,
  setHoveredInfo,
  setTooltipPos,
  tooltipPos,
  tooltipLoading,
  setTooltipLoading,
  interfacesData,
  fetchTopology,
  onUpdateInterface,
  loadingInterfaces,
  setLoadingInterfaces,
  onOpenInteractiveShell,
  onOpenLogs,
  onRestartPod,
  onDeleteNode,
  onDeleteLink,
  onDeleteExternal,
  onShowError,
  searchQuery = '',
  isBusy = false,
  onStartCapture,
  onStartTC,
  onStartTrace,
  onStartIperf,
  trace = null,
  linkKinds = null,
}) => {
  const containerRef = useRef(null);
  const hoverTimeoutRef = useRef(null);
  const hoverAbortRef = useRef(null);
  const dragInfoRef = useRef(null);
  // Defer single-click panel-open so a follow-up double-click can cancel it
  // (and open the shell instead, without opening the panel underneath).
  const nodeClickTimerRef = useRef(null);
  const NODE_CLICK_DELAY_MS = 220;
  // The press that may turn out a click on a node: where the pointer went
  // down and on which node, and what React Flow made of it.
  const pressRef = useRef(null);
  const { getViewport, setViewport, setCenter, zoomIn, zoomOut, fitView, getNodes, getEdges } =
    useReactFlow();

  // Single fit used by both the auto-fit and the fit button.
  const fitGraph = useCallback(
    () => fitView({ padding: FIT_PADDING, duration: FIT_DURATION }),
    [fitView]
  );

  // Auto-fit whenever the topology STRUCTURE changes (initial load, import,
  // modify): debounced so it waits for the force layout to settle
  const prevNodeIdsRef = useRef('');
  const fitTimerRef = useRef(null);
  useEffect(() => {
    const ids = nodes
      .filter((n) => n.type !== 'annotation')
      .map((n) => n.id)
      .sort()
      .join(',');
    if (ids === prevNodeIdsRef.current) return;
    prevNodeIdsRef.current = ids;
    if (fitTimerRef.current) clearTimeout(fitTimerRef.current);
    if (nodes.length === 0) return;
    fitTimerRef.current = setTimeout(fitGraph, FIT_DEBOUNCE_MS);
  }, [nodes, fitGraph]);
  useEffect(() => () => fitTimerRef.current && clearTimeout(fitTimerRef.current), []);
  const [locked, setLocked] = useState(() => {
    try {
      return localStorage.getItem('kubendt.graph.locked') === 'true';
    } catch {
      return false;
    }
  });
  const [repel, setRepel] = useState(() => {
    try {
      return localStorage.getItem('kubendt.graph.repel') === 'true';
    } catch {
      return false;
    }
  });
  const [contextMenu, setContextMenu] = useState(null);
  const [edgeContextMenu, setEdgeContextMenu] = useState(null);
  // The interfaces of a node in link order, as the link menu names them.
  const nodeInterfaces = (id) => [
    ...new Set(
      edges
        .map((e) =>
          e.source === id ? e.data?.localIntf : e.target === id ? e.data?.peerIntf : null
        )
        .filter(Boolean)
    ),
  ];
  const [interfaceContextMenu, setInterfaceContextMenu] = useState(null);
  // Nodes picked with a selection box or Ctrl-click. React Flow owns the
  // selection, this mirrors it for the chip and for Esc. The handler must be
  // stable and must not set a new array for the same selection: React Flow
  // re-registers it on every change of identity and the render loop never ends.
  const [selectedIds, setSelectedIds] = useState([]);
  const storeApi = useStoreApi();
  // True while a selection box is being dragged: interface labels go inert so
  // the box does not stop on them and no tooltip gets stuck.
  const [selecting, setSelecting] = useState(false);
  // The drawing tool: select, or the kind of annotation the next drag draws.
  const [tool, setTool] = useState('select');
  // The link tool's first pick, until the second one opens the dialog.
  const [linkFrom, setLinkFrom] = useState(null);
  useEffect(() => {
    if (tool !== 'link') setLinkFrom(null);
  }, [tool]);
  // A link's kind, said while the pointer is on the link.
  const [hoveredKind, setHoveredKind] = useState(null);
  const showKind = (event, edge) => {
    const bounds = containerRef.current?.getBoundingClientRect();
    if (!edge.data?.kind || !bounds) {
      setHoveredKind(null);
      return;
    }
    setHoveredKind({
      text: kindText(linkKinds?.kinds, edge.data.kind),
      x: event.clientX - bounds.left + 12,
      y: event.clientY - bounds.top + 12,
    });
  };
  useEffect(() => {
    if (locked || isBusy) setTool('select');
  }, [locked, isBusy]);
  // A tool owns the canvas only: a click anywhere else (the top bar, a
  // panel, the navbar) goes back to select first, as Esc does.
  useEffect(() => {
    if (tool === 'select') return undefined;
    const onDown = (e) => {
      if (!containerRef.current?.contains(e.target)) setTool('select');
    };
    document.addEventListener('pointerdown', onDown, true);
    return () => document.removeEventListener('pointerdown', onDown, true);
  }, [tool]);
  const onSelectionChange = useCallback(({ nodes: picked }) => {
    const ids = picked.map((n) => n.id);
    setSelectedIds((prev) =>
      prev.length === ids.length && prev.every((id, i) => id === ids[i]) ? prev : ids
    );
  }, []);

  // Last pointer that went down on the graph, for the capture in onSelectionStart.
  const pointerIdRef = useRef(1);
  // Where the last selection box began. React Flow takes any travel of the
  // mouse on the pane for a box and then fires no pane click, so a hand's
  // click that moves a pixel or two would leave the panels open.
  const boxStartRef = useRef(null);

  // React Flow blocks its own zoom while a box is open. Zooming is useful
  // right then (zoom out to reach more nodes), so do it here, around the
  // cursor. The box keeps its screen corners and picks nodes on the next move.
  // While the box is open React Flow also detaches its d3 zoom listener, so
  // setViewport alone moves d3's transform and not the one that renders:
  // the store gets the same transform by hand to keep both in step.
  const zoomWhileSelecting = (event) => {
    if (!selecting) return;
    const bounds = containerRef.current?.getBoundingClientRect();
    if (!bounds) return;
    const { x, y, zoom } = getViewport();
    const factor = Math.pow(2, -event.deltaY * (event.deltaMode === 1 ? 0.05 : 0.002));
    const next = Math.min(GRAPH_MAX_ZOOM, Math.max(GRAPH_MIN_ZOOM, zoom * factor));
    if (next === zoom) return;
    const px = event.clientX - bounds.left;
    const py = event.clientY - bounds.top;
    const nx = px - ((px - x) / zoom) * next;
    const ny = py - ((py - y) / zoom) * next;
    setViewport({ x: nx, y: ny, zoom: next });
    storeApi.setState({ transform: [nx, ny, next] });
  };

  // A click on the graph's background: the open panel plays its exit
  // animation instead of the selection being nulled outright, and the
  // panel unmounts itself when it ends.
  const closePanels = () => {
    if (onDeselect) {
      onDeselect();
    } else {
      setSelectedNodeInfo(null);
      if (setSelectedLink) setSelectedLink(null);
    }
    setContextMenu(null);
    setEdgeContextMenu(null);
    setInterfaceContextMenu(null);
  };

  const clearSelection = () => {
    if (selectedIds.length === 0) return;
    handleNodesChange(selectedIds.map((id) => ({ id, type: 'select', selected: false })));
  };

  // The graph as a picture, painted from the nodes, links and annotations
  // (graphPicture) with a margin around; nothing of the screen gets in.
  const exportImage = async ({ margin = 40, transparent = false } = {}) => {
    const icons = await loadIcons();
    const iconInsets = await loadIconInsets(icons);
    return paintGraph({
      nodes: getNodes(),
      edges: getEdges(),
      margin,
      transparent,
      tokens: readTokens(),
      icons,
      iconInsets,
      interfaceStatus: (pod, iface) => interfacesData?.[pod]?.interfaces?.[iface],
      legend: legendEntries(linkKinds?.kinds, edges),
    });
  };
  useEffect(() => {
    if (exportImageRef) exportImageRef.current = exportImage;
  });

  // Picking a tool drops the selection, so no style bar or resizer hangs
  // over the canvas while it is active.
  const pickTool = (next) => {
    if (next !== 'select') clearSelection();
    setTool(next);
  };

  useEffect(() => {
    const onKey = (e) => {
      const tag = e.target?.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
      if (e.key === 'Escape') {
        setTool('select');
        if (selectedIds.length === 0) return;
        handleNodesChange(selectedIds.map((id) => ({ id, type: 'select', selected: false })));
        return;
      }
      // Delete takes the selected annotations that are not locked; a pod
      // goes from its menu.
      if ((e.key === 'Delete' || e.key === 'Backspace') && onDeleteAnnotations) {
        const locked = new Set(nodes.filter((n) => n.data?.locked).map((n) => n.id));
        const ids = selectedIds.filter((id) => isAnnotationId(id) && !locked.has(id));
        if (ids.length > 0) onDeleteAnnotations(ids);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedIds, nodes]);

  // Remember the lock / repulsion toggles across sessions.
  useEffect(() => {
    try {
      localStorage.setItem('kubendt.graph.locked', String(locked));
    } catch {
      /* localStorage unavailable, ignore */
    }
  }, [locked]);
  useEffect(() => {
    try {
      localStorage.setItem('kubendt.graph.repel', String(repel));
    } catch {
      /* localStorage unavailable, ignore */
    }
  }, [repel]);

  const normalizedSearch = (searchQuery || '').trim().toLowerCase();
  const matchedNodeIds = useMemo(() => {
    if (!normalizedSearch) return null;
    const matched = new Set();
    for (const n of nodes) {
      const label = n.data?.label?.toLowerCase() || '';
      const id = n.id?.toLowerCase() || '';
      if (label.includes(normalizedSearch) || id.includes(normalizedSearch)) {
        matched.add(n.id);
      }
    }
    return matched;
  }, [nodes, normalizedSearch]);

  // Arrow-key panning. Skip when a node is focused, ReactFlow's built-in
  // a11y already moves the node, so we let it win.
  useEffect(() => {
    const PAN_STEP = 60;
    const handleKeydown = (e) => {
      if (!['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(e.key)) return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      // While a trace is active the panel owns the arrows (steps the packet).
      if (trace) return;

      // Don't pan while the user is typing in any input / editor (CodeMirror, modals, etc.)
      const t = e.target;
      if (
        t instanceof HTMLInputElement ||
        t instanceof HTMLTextAreaElement ||
        t instanceof HTMLSelectElement ||
        (t && t.isContentEditable) ||
        (t && t.closest && (t.closest('.cm-editor') || t.closest("[role='dialog']")))
      ) {
        return;
      }

      // If a graph node is focused, let ReactFlow handle moving it with the arrows.
      if (t && t.closest && t.closest('.react-flow__node')) return;

      e.preventDefault();
      const vp = getViewport();
      let dx = 0,
        dy = 0;
      switch (e.key) {
        case 'ArrowUp':
          dy = PAN_STEP;
          break;
        case 'ArrowDown':
          dy = -PAN_STEP;
          break;
        case 'ArrowLeft':
          dx = PAN_STEP;
          break;
        case 'ArrowRight':
          dx = -PAN_STEP;
          break;
        default:
          return;
      }
      setViewport({ x: vp.x + dx, y: vp.y + dy, zoom: vp.zoom });
    };
    document.addEventListener('keydown', handleKeydown);
    return () => document.removeEventListener('keydown', handleKeydown);
  }, [getViewport, setViewport, trace]);

  const fetchInterfaceInfo = async (podName, intfName, mouseEvent, signal) => {
    setTooltipLoading(true);
    try {
      const intfQuery = intfName ? `?intf=${encodeURIComponent(intfName)}` : '';
      const res = await fetch(`${API_BASE_URL}/pods/ips/${namespace}/${podName}${intfQuery}`, {
        signal,
      });
      if (signal?.aborted) return;
      const data = await res.json();
      const match = data.interfaces.find((i) => i.interface === intfName);

      if (match && containerRef.current) {
        const bounds = containerRef.current.getBoundingClientRect();
        const relativeX = mouseEvent.clientX - bounds.left;
        const relativeY = mouseEvent.clientY - bounds.top;

        setHoveredInfo({
          label: intfName,
          addresses: interfaceAddresses(match),
          mac: match.mac,
          guestInterface: match.guestInterface,
        });

        setTooltipPos({
          x: relativeX + 10,
          y: relativeY + 10,
        });
      }
    } catch (err) {
      if (err.name !== 'AbortError') console.error('❌ Error fetching IP/MAC data:', err);
    } finally {
      if (!signal?.aborted) setTooltipLoading(false);
    }
  };

  const toggleLinkState = async (pod, iface, currentStatus) => {
    const key = `${pod}:${iface}`;
    setLoadingInterfaces((prev) => new Set([...prev, key]));
    const actionType = currentStatus ? 'link_down' : 'link_up';
    try {
      const toggled = await fetch(`${API_BASE_URL}/network/configure/${namespace}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          targets: [
            {
              pod,
              actions: [
                {
                  type: actionType,
                  iface,
                  options: { persist_history: false },
                },
              ],
            },
          ],
        }),
      });
      await configureOutcome(toggled);
      // Targeted refresh: only fetch the affected pod/interface instead of the full namespace
      const res = await fetch(
        `${API_BASE_URL}/pods/ips/${namespace}/${pod}?intf=${encodeURIComponent(iface)}`
      );
      if (res.ok) {
        const data = await res.json();
        const match = data.interfaces?.find((i) => i.interface === iface);
        if (match !== undefined && onUpdateInterface) {
          onUpdateInterface(pod, iface, match.state === 'up');
        }
      } else {
        await fetchTopology();
      }
    } catch (err) {
      if (onShowError) {
        const why = err?.message ? ` ${err.message}` : '';
        onShowError(`Could not toggle interface state on ${pod}:${iface}.${why}`);
      } else console.error('Error toggling interface state:', err);
    } finally {
      setLoadingInterfaces((prev) => {
        const next = new Set(prev);
        next.delete(key);
        return next;
      });
    }
  };

  const selectedNodeId = selectedNodeInfo?.name || selectedNodeInfo?.id;

  const displayedEdges = edges.map((e) => {
    let styled = e;
    // A link's kind draws it: a bolt on a serial one, dashes or dots on one
    // with no cable. They sit under the styles below, which keep their own.
    const stroke = strokeOfKind(linkKinds?.kinds, e.data?.kind);
    if (stroke !== 'solid') {
      styled = {
        ...styled,
        data: { ...styled.data, stroke },
        style: {
          ...dashOf(stroke),
          strokeLinejoin: 'round',
          ...styled.style,
        },
      };
    }
    // When the user is searching, dim every link that doesn't touch a match.
    if (matchedNodeIds) {
      const touchesMatch = matchedNodeIds.has(e.source) || matchedNodeIds.has(e.target);
      styled = {
        ...styled,
        style: { ...styled.style, opacity: touchesMatch ? 1 : 0.12 },
      };
    }
    // Selecting a node lights up its links so you can see what it connects to.
    // Solid blue + flow animation, distinct from a directly selected link
    // (which is dashed below).
    if (selectedNodeId && (e.source === selectedNodeId || e.target === selectedNodeId)) {
      styled = {
        ...styled,
        style: {
          ...styled.style,
          stroke: 'var(--graph-edge-selected)',
          strokeWidth: (styled.style?.strokeWidth || 2) + 0.8,
        },
        animated: true,
      };
    }
    if (selectedLink && e.id === selectedLink.id) {
      styled = {
        ...styled,
        style: {
          ...styled.style,
          stroke: 'var(--graph-edge-selected)',
          strokeWidth: (styled.style?.strokeWidth || 2) + 1,
          // A radio or Wi-Fi link keeps the dashes that tell it apart.
          strokeDasharray: dashOf(stroke).strokeDasharray || '8 4',
        },
        animated: true,
      };
    }
    if (e.data?.creating) {
      styled = {
        ...styled,
        style: {
          ...styled.style,
          stroke: 'var(--success-accent)',
          strokeWidth: (styled.style?.strokeWidth || 2) + 1,
          strokeDasharray: '6,4',
          opacity: 0.9,
        },
        animated: true,
      };
    }
    if (e.data?.deleting) {
      styled = {
        ...styled,
        style: {
          ...styled.style,
          stroke: 'var(--danger)',
          strokeWidth: (styled.style?.strokeWidth || 2) + 1,
          strokeDasharray: '6,4',
          opacity: 0.85,
        },
        animated: true,
      };
    }
    // A flowing link moves a whole period of its own dashes, or the pattern
    // jumps at every loop of the stock animation's ten pixels.
    const period = styled.animated ? dashPeriod(styled.style?.strokeDasharray) : 0;
    if (period > 0) {
      styled = {
        ...styled,
        className: `${styled.className || ''} link-flow`.trim(),
        style: { ...styled.style, '--link-period': period },
      };
    }
    return styled;
  });

  // Under a tool nothing moves, and nopan keeps a double click on a node
  // from zooming, as it does on a draggable one.
  const inert = tool !== 'select';
  const displayedNodes = nodes.map((n) => {
    let next = inert ? { ...n, draggable: false, className: 'nopan' } : n;
    if (n.type === 'annotation') return next;
    if (n.id === selectedNodeId || n.id === linkFrom) {
      next = { ...next, data: { ...next.data, selected: true } };
    }
    if (matchedNodeIds && !matchedNodeIds.has(n.id)) {
      next = { ...next, style: { ...next.style, opacity: 0.18 } };
    } else if (matchedNodeIds && matchedNodeIds.has(n.id)) {
      next = { ...next, style: { ...next.style, opacity: 1 } };
    }
    return next;
  });

  // Single-match result: pan to centre without changing zoom (setCenter,
  // not fitView, fitView would reset the user's zoom level).
  useEffect(() => {
    if (!matchedNodeIds || matchedNodeIds.size === 0 || matchedNodeIds.size > 1) return;
    const id = [...matchedNodeIds][0];
    const node = nodes.find((n) => n.id === id);
    if (!node || !node.position) return;
    const cx = node.position.x + NODE_SIZE / 2;
    const cy = node.position.y + NODE_SIZE / 2;
    try {
      const { zoom } = getViewport();
      setCenter(cx, cy, { zoom, duration: 300 });
    } catch {
      /* setCenter may not be ready on first render */
    }
  }, [matchedNodeIds, nodes, getViewport, setCenter]);

  // A click on a node, from React Flow's own event or from the press below.
  const nodeClicked = (event, node) => {
    if (isBusy) return;
    // The link tool: a first pod, then the one at the other end; a
    // second click on the first lets it go.
    if (tool === 'link') {
      if (node.type === 'annotation' || node.data?.type === 'external') return;
      if (!linkFrom || linkFrom === node.id) {
        setLinkFrom(linkFrom ? null : node.id);
        return;
      }
      onAddLink?.(linkFrom, node.id);
      setTool('select');
      return;
    }
    // The delete tool takes the shape it clicks, a locked one stays.
    if (tool === 'delete') {
      if (node.type === 'annotation' && !node.data?.locked) onDeleteAnnotations?.([node.id]);
      return;
    }
    if (node.type === 'annotation') return;
    // Shift or Ctrl and a click adds the node to the selection, React
    // Flow handles that; the info panel stays as it is.
    if (event?.shiftKey || event?.ctrlKey || event?.metaKey) return;
    // External nodes don't have a shell, open the info panel immediately.
    if (node.data?.type === 'external') {
      setSelectedNodeInfo(node.data.fullInfo || null);
      if (setSelectedLink) setSelectedLink(null);
      setContextMenu(null);
      setEdgeContextMenu(null);
      setInterfaceContextMenu(null);
      return;
    }
    // Defer so a follow-up double-click can cancel and open the shell instead.
    if (nodeClickTimerRef.current) clearTimeout(nodeClickTimerRef.current);
    nodeClickTimerRef.current = setTimeout(() => {
      nodeClickTimerRef.current = null;
      setSelectedNodeInfo(node.data.fullInfo || null);
      if (setSelectedLink) setSelectedLink(null);
      setContextMenu(null);
      setEdgeContextMenu(null);
      setInterfaceContextMenu(null);
    }, NODE_CLICK_DELAY_MS);
  };

  return (
    <div
      ref={containerRef}
      className={`graph-container${selecting ? ' selecting' : ''}${tool === 'delete' ? ' tool-delete' : ''}`}
      onPointerDownCapture={(event) => {
        pointerIdRef.current = event.pointerId;
        const on = event.button === 0 ? event.target.closest?.('.react-flow__node') : null;
        pressRef.current = on
          ? { id: on.getAttribute('data-id'), x: event.clientX, y: event.clientY }
          : null;
      }}
      onPointerUpCapture={(event) => {
        // React Flow drags with d3, which swallows the click as soon as the
        // mouse travels a pixel, and starts no drag under its threshold: a
        // hand that is not perfectly still would get nothing. The press is
        // taken for the click it was once the events of this release are out.
        const press = pressRef.current;
        if (!press || event.button !== 0) return;
        const travel = Math.hypot(event.clientX - press.x, event.clientY - press.y);
        const keys = { shiftKey: event.shiftKey, ctrlKey: event.ctrlKey, metaKey: event.metaKey };
        setTimeout(() => {
          if (press.clicked || press.dragged || travel >= CLICK_TRAVEL) return;
          const node = getNodes().find((n) => n.id === press.id);
          if (!node) return;
          // The click would have picked it too, an annotation has nothing else.
          if (tool === 'select') storeApi.getState().addSelectedNodes([node.id]);
          nodeClicked(keys, node);
        }, 0);
      }}
      onWheel={zoomWhileSelecting}
    >
      <ReactFlow
        nodes={displayedNodes}
        edges={displayedEdges}
        onNodesChange={handleNodesChange}
        onEdgesChange={onEdgesChange}
        panOnDrag={[2]}
        selectionOnDrag
        selectionMode={SelectionMode.Partial}
        deleteKeyCode={null}
        onSelectionChange={onSelectionChange}
        multiSelectionKeyCode={MULTI_SELECT_KEYS}
        onSelectionStart={(event) => {
          boxStartRef.current = { x: event.clientX, y: event.clientY };
          setSelecting(true);
          // Keep every mouse event on the pane until the button is released,
          // so the box survives the minimap, the controls or the top bar.
          try {
            event.currentTarget.setPointerCapture(pointerIdRef.current);
          } catch {
            /* no active pointer, the box just ends at the pane edge */
          }
          clearTimeout(hoverTimeoutRef.current);
          hoverAbortRef.current?.abort();
          setHoveredInfo(null);
          setContextMenu(null);
          setEdgeContextMenu(null);
          setInterfaceContextMenu(null);
        }}
        onSelectionEnd={(event) => {
          setSelecting(false);
          // A box smaller than a drag is a click that moved: it closes the
          // panels as one that did not move does. A still click already went
          // through onPaneClick.
          const start = boxStartRef.current;
          boxStartRef.current = null;
          const moved =
            start && event
              ? Math.hypot(event.clientX - start.x, event.clientY - start.y)
              : Infinity;
          if (moved > 0 && moved < CLICK_TRAVEL && selectedIds.length === 0) closePanels();
        }}
        nodesDraggable={!isBusy && !locked}
        // Under a tool a click must not pick the pod or the link it lands on.
        elementsSelectable={tool === 'select'}
        nodeDragThreshold={CLICK_TRAVEL}
        minZoom={GRAPH_MIN_ZOOM}
        maxZoom={GRAPH_MAX_ZOOM}
        proOptions={{ hideAttribution: true }}
        onPaneContextMenu={(e) => e.preventDefault()}
        onNodeClick={(event, node) => {
          if (pressRef.current) pressRef.current.clicked = true;
          nodeClicked(event, node);
        }}
        onNodeDoubleClick={(_, node) => {
          // The second press of the pair is no click of its own.
          if (pressRef.current) pressRef.current.clicked = true;
          if (nodeClickTimerRef.current) {
            clearTimeout(nodeClickTimerRef.current);
            nodeClickTimerRef.current = null;
          }
          if (isBusy || tool !== 'select') return;
          if (node.type === 'annotation') return;
          if (node.data?.type === 'external') return;
          if (!onOpenInteractiveShell) return;
          const info = node.data?.fullInfo;
          if (!info) return;
          const mode = preferredShellMode(info.shells);
          onOpenInteractiveShell(info, mode);
        }}
        onEdgeMouseEnter={showKind}
        onEdgeMouseMove={showKind}
        onEdgeMouseLeave={() => setHoveredKind(null)}
        onEdgeClick={(_, edge) => {
          if (isBusy || tool !== 'select') return;
          if (setSelectedLink) setSelectedLink(edge);
          setSelectedNodeInfo(null);
          setContextMenu(null);
          setEdgeContextMenu(null);
          setInterfaceContextMenu(null);
        }}
        onNodeContextMenu={(e, node) => {
          e.preventDefault();

          if (isBusy || tool !== 'select') return;
          if (node.type === 'annotation') return;

          setEdgeContextMenu(null);
          setInterfaceContextMenu(null);
          setContextMenu({
            x: e.clientX,
            y: e.clientY,
            node: node.data,
            nodeId: node.id,
          });
        }}
        onEdgeContextMenu={(e, edge) => {
          e.preventDefault();

          if (isBusy || tool !== 'select') return;

          // External-endpoint edges aren't deletable through modify-network
          const sourceType = nodes.find((n) => n.id === edge.source)?.data?.type;
          const targetType = nodes.find((n) => n.id === edge.target)?.data?.type;
          const involvesExternal = sourceType === 'external' || targetType === 'external';

          setContextMenu(null);
          setInterfaceContextMenu(null);
          setEdgeContextMenu({
            x: e.clientX,
            y: e.clientY,
            edge,
            involvesExternal,
            sourceLabel: nodes.find((n) => n.id === edge.source)?.data?.label || edge.source,
            targetLabel: nodes.find((n) => n.id === edge.target)?.data?.label || edge.target,
          });
        }}
        onPaneClick={closePanels}
        onNodeDragStart={(_, node) => {
          if (pressRef.current) pressRef.current.dragged = true;
          if (!node) return;
          setContextMenu(null);
          setEdgeContextMenu(null);
          setInterfaceContextMenu(null);
          dragInfoRef.current = {
            nodeId: node.id,
            position: { ...node.position },
            time: Date.now(),
          };
        }}
        onNodeDragStop={(dragEvent, node, draggedNodes) => {
          const info = dragInfoRef.current;
          dragInfoRef.current = null;
          if (node.type === 'annotation') return;
          // A group drag moves the selection as a block: no click fallback and
          // no bounce, the arrangement the user made inside the block stays.
          if (draggedNodes && draggedNodes.length > 1) return;
          if (!info || info.nodeId !== node.id) return;

          const dx = node.position.x - info.position.x;
          const dy = node.position.y - info.position.y;
          const dist = Math.sqrt(dx * dx + dy * dy);
          const elapsed = Date.now() - info.time;

          // A drag that went less than a click's travel was a click, however
          // long it took, and so was a short flick. Both read on screen: the
          // graph's own units grow and shrink with the zoom, a hand does not.
          const press = pressRef.current;
          const travel =
            press && Number.isFinite(dragEvent?.clientX)
              ? Math.hypot(dragEvent.clientX - press.x, dragEvent.clientY - press.y)
              : dist;
          if (travel < CLICK_TRAVEL || (elapsed < 250 && travel < 25)) {
            onNodesChange([{ id: node.id, type: 'position', position: info.position }]);
            if (dragEvent?.shiftKey || dragEvent?.ctrlKey || dragEvent?.metaKey) return;
            setSelectedNodeInfo(node.data?.fullInfo || null);
            if (setSelectedLink) setSelectedLink(null);
          } else if (onNodeDropRelax && repel && !dragEvent?.ctrlKey && !dragEvent?.metaKey) {
            // Real drag: bounce the dropped node out if it landed on top of
            // another. Skipped when repulsion is off or Ctrl/Cmd is held, so
            // nodes can be placed close on purpose.
            onNodeDropRelax(node.id, node.position);
          }
        }}
        onMoveStart={() => {
          setContextMenu(null);
          setEdgeContextMenu(null);
          setInterfaceContextMenu(null);
        }}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
      >
        {tool !== 'select' && tool !== 'delete' && tool !== 'link' && onAddAnnotation && (
          <AnnotationDrawLayer
            kind={tool}
            onDraw={(kind, rect) => {
              clearSelection();
              onAddAnnotation(kind, rect);
            }}
            onDone={() => setTool('select')}
          />
        )}
        <MiniMapOverlay selectedNodeId={selectedNodeInfo?.id} />
        {/* Custom controls: zoom and fit are animated with a duration so they
            glide (the built-in Controls can't animate the +/- without firing
            twice). Also lets us style them to match the app. */}
        <Panel position="bottom-left" className="graph-controls-stack">
          <div className="graph-controls">
            <button
              type="button"
              className="graph-control-btn"
              title="Zoom in"
              onClick={() => zoomIn({ duration: 150 })}
            >
              <PlusIcon className="app-icon" aria-hidden="true" />
            </button>
            <button
              type="button"
              className="graph-control-btn"
              title="Zoom out"
              onClick={() => zoomOut({ duration: 150 })}
            >
              <MinusIcon className="app-icon" aria-hidden="true" />
            </button>
            <button type="button" className="graph-control-btn" title="Fit view" onClick={fitGraph}>
              <MaximizeIcon className="app-icon" aria-hidden="true" />
            </button>
            <button
              type="button"
              className="graph-control-btn"
              title={locked ? 'Unlock node dragging' : 'Lock node dragging'}
              onClick={() => setLocked((v) => !v)}
            >
              {locked ? (
                <LockIcon className="app-icon" aria-hidden="true" />
              ) : (
                <UnlockIcon className="app-icon" aria-hidden="true" />
              )}
            </button>
            <button
              type="button"
              className={`graph-control-btn${repel ? ' graph-control-btn-active' : ''}`}
              title={
                repel
                  ? 'Node repulsion on (nodes spread apart on drop). Hold Ctrl to place close.'
                  : 'Node repulsion off (nodes can overlap)'
              }
              onClick={() => setRepel((v) => !v)}
            >
              <MagnetIcon className="app-icon" aria-hidden="true" />
            </button>
          </div>
          <AnnotationToolbar
            tool={tool}
            setTool={pickTool}
            disabled={isBusy || locked}
            canLink={!!onAddLink}
          />
        </Panel>
        {tool === 'link' && (
          <Panel position="top-center" className="graph-selection-chip">
            <span>
              {linkFrom
                ? `From ${linkFrom}: now the node at the other end`
                : 'Click the first node'}
              <span className="graph-selection-hint"> · Esc cancels</span>
            </span>
            <button type="button" title="Cancel" onClick={() => setTool('select')}>
              <CloseIcon className="app-icon" aria-hidden="true" />
            </button>
          </Panel>
        )}
        {selectedIds.length > 1 && (
          <Panel position="top-center" className="graph-selection-chip">
            <span>
              {selectedIds.length} nodes selected
              <span className="graph-selection-hint">
                {' '}
                · drag one to move them, Shift+click adds, Esc clears
              </span>
            </span>
            <button type="button" title="Clear selection" onClick={clearSelection}>
              <CloseIcon className="app-icon" aria-hidden="true" />
            </button>
          </Panel>
        )}
        {repel && (
          <Panel position="bottom-center" className="graph-repel-hint">
            Hold <kbd>Ctrl</kbd> while dragging to place nodes close
          </Panel>
        )}
        <Background gap={12} size={1} />
        <EdgeLabelRenderer>
          {edges.map((edge) => {
            const sourceNode = nodes.find((n) => n.id === edge.source);
            const targetNode = nodes.find((n) => n.id === edge.target);
            if (!sourceNode || !targetNode) return null;

            const sourceCenter = {
              x: sourceNode.position.x + NODE_SIZE / 2,
              y: sourceNode.position.y + NODE_SIZE / 2,
            };
            const targetCenter = {
              x: targetNode.position.x + NODE_SIZE / 2,
              y: targetNode.position.y + NODE_SIZE / 2,
            };

            const dx = targetCenter.x - sourceCenter.x;
            const dy = targetCenter.y - sourceCenter.y;
            const length = Math.sqrt(dx * dx + dy * dy) || 1;

            const ux = dx / length;
            const uy = dy / length;
            // Parallel links are drawn shifted along the normal (LinkEdge),
            // so their labels move with them.
            const offset = edge.data?.offset || 0;
            const ox = -uy * offset;
            const oy = ux * offset;
            // Place the label ON the cable line (along the real link direction),
            // at the distance where that direction crosses the node's ellipse
            // (radius h sideways, v up/down). This keeps the V/H tuning but,
            // unlike (ux*h, uy*v), never drifts a diagonal label off its cable —
            // which matters on hubs like switch-0 with links at many angles.
            // The downward shift (name clearance) is faded by how vertical the
            // link is, so horizontal labels stay centered on the cable.
            const sr = labelRadii(iconOf(sourceNode.data), NODE_SIZE);
            const tr = labelRadii(iconOf(targetNode.data), NODE_SIZE);
            const vfactor = Math.abs(uy);
            const srcR = 1 / Math.hypot(ux / sr.h, uy / sr.v);
            const tgtR = 1 / Math.hypot(ux / tr.h, uy / tr.v);
            // Staggered labels of a bundle move along the cable by column, with
            // the columns squeezed together when the cable is short.
            const columns = edge.data?.labelColumns || 1;
            const stagger =
              columns > 1
                ? (edge.data?.labelStep || 0) *
                  Math.min(
                    LABEL_STAGGER,
                    Math.max(0, (length - srcR - tgtR - LABEL_STAGGER) / (2 * (columns - 1)))
                  )
                : 0;
            const srcPt = {
              x: sourceCenter.x + ux * (srcR + stagger) + ox,
              y: sourceCenter.y + uy * (srcR + stagger) + sr.s * vfactor + oy,
            };
            const tgtPt = {
              x: targetCenter.x - ux * (tgtR + stagger) + ox,
              y: targetCenter.y - uy * (tgtR + stagger) + tr.s * vfactor + oy,
            };

            const localStatus = interfacesData?.[edge.source]?.interfaces?.[edge.data?.localIntf];
            const peerStatus = interfacesData?.[edge.target]?.interfaces?.[edge.data?.peerIntf];

            // Centre point for the optional link-name badge
            const midX = (sourceCenter.x + targetCenter.x) / 2 + ox;
            const midY = (sourceCenter.y + targetCenter.y) / 2 + oy;

            // Dim labels too on edges that don't touch a search match.
            const dimmedByLabel =
              !!matchedNodeIds &&
              !matchedNodeIds.has(edge.source) &&
              !matchedNodeIds.has(edge.target);

            return (
              <React.Fragment key={edge.id}>
                {sourceNode?.data?.type !== 'external' && (
                  <EdgeLabel
                    x={srcPt.x}
                    y={srcPt.y}
                    intfName={edge.data?.localIntf}
                    status={localStatus}
                    loading={loadingInterfaces.has(`${edge.source}:${edge.data?.localIntf}`)}
                    dimmed={dimmedByLabel}
                    onClick={() => {
                      if (isBusy || tool !== 'select') return;
                      toggleLinkState(edge.source, edge.data?.localIntf, localStatus);
                    }}
                    onRightClick={(e) => {
                      if (isBusy || tool !== 'select') return;
                      setInterfaceContextMenu({
                        x: e.clientX,
                        y: e.clientY,
                        pod: edge.source,
                        iface: edge.data?.localIntf,
                        status: localStatus,
                      });
                    }}
                    onHover={(e) => {
                      if (isBusy || (e && tool !== 'select')) return;
                      if (e) {
                        if (containerRef.current) {
                          const bounds = containerRef.current.getBoundingClientRect();
                          setTooltipPos({
                            x: e.clientX - bounds.left + 10,
                            y: e.clientY - bounds.top + 10,
                          });
                          setHoveredInfo({ label: edge.data?.localIntf });
                          setTooltipLoading(true);
                        }
                        hoverTimeoutRef.current = setTimeout(() => {
                          hoverAbortRef.current = new AbortController();
                          fetchInterfaceInfo(
                            edge.source,
                            edge.data?.localIntf,
                            e,
                            hoverAbortRef.current.signal
                          );
                        }, 500);
                      } else {
                        clearTimeout(hoverTimeoutRef.current);
                        hoverAbortRef.current?.abort();
                        setHoveredInfo(null);
                      }
                    }}
                  />
                )}
                {targetNode?.data?.type !== 'external' && (
                  <EdgeLabel
                    x={tgtPt.x}
                    y={tgtPt.y}
                    intfName={edge.data?.peerIntf}
                    status={peerStatus}
                    loading={loadingInterfaces.has(`${edge.target}:${edge.data?.peerIntf}`)}
                    dimmed={dimmedByLabel}
                    onClick={() => {
                      if (isBusy || tool !== 'select') return;
                      toggleLinkState(edge.target, edge.data?.peerIntf, peerStatus);
                    }}
                    onRightClick={(e) => {
                      if (isBusy || tool !== 'select') return;
                      setInterfaceContextMenu({
                        x: e.clientX,
                        y: e.clientY,
                        pod: edge.target,
                        iface: edge.data?.peerIntf,
                        status: peerStatus,
                      });
                    }}
                    onHover={(e) => {
                      if (isBusy || (e && tool !== 'select')) return;
                      if (e) {
                        if (containerRef.current) {
                          const bounds = containerRef.current.getBoundingClientRect();
                          setTooltipPos({
                            x: e.clientX - bounds.left + 10,
                            y: e.clientY - bounds.top + 10,
                          });
                          setHoveredInfo({ label: edge.data?.peerIntf });
                          setTooltipLoading(true);
                        }
                        hoverTimeoutRef.current = setTimeout(() => {
                          hoverAbortRef.current = new AbortController();
                          fetchInterfaceInfo(
                            edge.target,
                            edge.data?.peerIntf,
                            e,
                            hoverAbortRef.current.signal
                          );
                        }, 500);
                      } else {
                        clearTimeout(hoverTimeoutRef.current);
                        hoverAbortRef.current?.abort();
                        setHoveredInfo(null);
                      }
                    }}
                  />
                )}
                {edge.data?.linkName && (
                  <LinkNameLabel
                    x={midX}
                    y={midY}
                    name={edge.data.linkName}
                    dimmed={dimmedByLabel}
                  />
                )}
              </React.Fragment>
            );
          })}
          {trace &&
            Array.isArray(trace.waypoints) &&
            trace.waypoints.length >= 1 &&
            (trace.waypoints.length > 1 || trace.drop) &&
            (() => {
              const centerOf = (pod) => {
                const n = nodes.find((x) => x.id === pod);
                if (!n || !n.position) return null;
                return { x: n.position.x + NODE_SIZE / 2, y: n.position.y + NODE_SIZE / 2 };
              };
              // Graph centroid → direction to fling the packet "toward the
              // internet" (a hop that leaves the topology).
              let cx = 0;
              let cy = 0;
              let cnt = 0;
              for (const n of nodes) {
                if (n.position) {
                  cx += n.position.x + NODE_SIZE / 2;
                  cy += n.position.y + NODE_SIZE / 2;
                  cnt += 1;
                }
              }
              if (cnt) {
                cx /= cnt;
                cy /= cnt;
              }
              const outward = (from) => {
                if (!from) return null;
                let dx = from.x - cx;
                let dy = from.y - cy;
                const d = Math.sqrt(dx * dx + dy * dy);
                if (d < 1) {
                  dx = 0.7;
                  dy = -0.7;
                } else {
                  dx /= d;
                  dy /= d;
                }
                return { x: from.x + dx * 90, y: from.y + dy * 90 };
              };
              // Resolve every waypoint to a point. "__internet__" waypoints all
              // sit at the same outward point, derived from the last real node.
              const wps = trace.waypoints;
              const pts = [];
              let lastReal = centerOf(wps[0].pod);
              for (let i = 0; i < wps.length; i += 1) {
                if (wps[i].pod === '__internet__') {
                  pts.push(outward(lastReal));
                } else {
                  const c = centerOf(wps[i].pod);
                  pts.push(c);
                  if (c) lastReal = c;
                }
              }
              // A leg that names its cable is drawn on it: shifted like the
              // edge when several links join the two nodes.
              const shifts = wps.map((wp) => {
                const edge = edgeOfLeg(edges, wp.leg);
                return edge
                  ? edgeShift(edge, centerOf(edge.source), centerOf(edge.target))
                  : { x: 0, y: 0 };
              });
              const at = (p, i) => p && { x: p.x + shifts[i].x, y: p.y + shifts[i].y };
              const els = [];
              for (let i = 1; i < wps.length; i += 1) {
                const a = at(pts[i - 1], i);
                const b = at(pts[i], i);
                if (!a || !b) continue;
                const done = i <= trace.step;
                const active = i === trace.step;
                const seg = wps[i].seg;
                const dx = b.x - a.x;
                const dy = b.y - a.y;
                const len = Math.sqrt(dx * dx + dy * dy);
                const angle = (Math.atan2(dy, dx) * 180) / Math.PI;
                // Internet egress draws a blinking arrow, not a line. Only on
                // the step that leaves the last real node, not on the following
                // internet steps that sit at the same point.
                if (seg === 'internet') {
                  if (wps[i - 1].pod === '__internet__' || len < 1) continue;
                  const mx = (a.x + b.x) / 2;
                  const my = (a.y + b.y) / 2;
                  els.push(
                    <div
                      key={`trace-out-${i}`}
                      className={`trace-out${done || active ? ' trace-out-on' : ''}`}
                      style={{
                        transformOrigin: '50% 50%',
                        transform: `translate(${mx}px, ${my}px) translate(-50%, -50%) rotate(${angle}deg)`,
                      }}
                    >
                      ➤➤➤
                    </div>
                  );
                  continue;
                }
                if (len < 1) continue; // zero-length, nothing to draw
                els.push(
                  <div
                    key={`trace-seg-${i}`}
                    className={`trace-seg${done ? ' trace-seg-done' : ''}${active ? ' trace-seg-active' : ''}${seg === 'tunnel' ? ' trace-seg-tunnel' : ''}${seg === 'external' ? ' trace-seg-external' : ''}${wps[i].estimated ? ' trace-seg-estimated' : ''}`}
                    style={{
                      transformOrigin: '0 50%',
                      transform: `translate(${a.x}px, ${a.y - 1.5}px) rotate(${angle}deg)`,
                      width: `${len}px`,
                    }}
                  />
                );
              }
              const curStep = Math.min(trace.step, wps.length - 1);
              const pos = at(pts[curStep], curStep);
              const leaving = curStep > 0 && wps[curStep] && wps[curStep].seg === 'internet';
              // The packet dies at its own final spot, wherever it ended. Dim
              // the envelope there and stamp the mark over it, not over a node
              // behind it.
              const atEnd = curStep === wps.length - 1;
              const atDeath = !!trace.drop && atEnd;
              const arrived = !!trace.delivered && atEnd;
              if (pos) {
                // Packet = an inline SVG envelope; the drop ✕ (dropped) or the
                // ✓ (delivered) is a sibling SVG inside the SAME container, so
                // it shares the packet's position and, on a drop, its fade.
                els.push(
                  <div
                    key="trace-packet"
                    className={`trace-packet${atDeath ? ' trace-packet-dropped' : leaving ? ' trace-packet-out' : ''}`}
                    style={{ transform: `translate(${pos.x}px, ${pos.y}px) translate(-50%, -50%)` }}
                  >
                    <PacketEnvelope
                      className="trace-packet-env"
                      width="24"
                      height="24"
                      aria-hidden="true"
                    />
                    {atDeath && (
                      <PacketDrop
                        className="trace-packet-x"
                        width="18"
                        height="18"
                        aria-hidden="true"
                      />
                    )}
                    {arrived && (
                      <PacketCheck
                        className="trace-packet-x"
                        width="18"
                        height="18"
                        aria-hidden="true"
                      />
                    )}
                  </div>
                );
              }
              return els;
            })()}
        </EdgeLabelRenderer>
      </ReactFlow>

      {hoveredKind && !hoveredInfo && (
        <div
          className="tooltip"
          style={{ left: hoveredKind.x, top: hoveredKind.y, fontSize: `${NODE_SIZE / 5}px` }}
        >
          <div className="tooltip-title">{hoveredKind.text}</div>
        </div>
      )}
      {hoveredInfo && (
        <div
          className="tooltip"
          style={{
            left: tooltipPos.x,
            top: tooltipPos.y,
            fontSize: `${NODE_SIZE / 5}px`,
          }}
        >
          <div className="tooltip-title">
            {hoveredInfo.label}
            {hoveredInfo.guestInterface && hoveredInfo.guestInterface !== hoveredInfo.label && (
              <span className="tooltip-guest">{hoveredInfo.guestInterface}</span>
            )}
          </div>
          {tooltipLoading ? (
            <div className="tooltip-muted">…</div>
          ) : (
            <>
              {hoveredInfo.addresses?.map((addr) => (
                <div className="tooltip-addr" key={addr}>
                  {addr}
                </div>
              ))}
              <div className="tooltip-muted">{hoveredInfo.mac || 'MAC unknown'}</div>
            </>
          )}
        </div>
      )}

      {contextMenu && (
        <ContextMenu
          x={contextMenu.x}
          y={contextMenu.y}
          node={contextMenu.node}
          onClose={() => setContextMenu(null)}
          onOpenInfoPanel={() => {
            const pod = nodes.find((n) => n.id === contextMenu.nodeId)?.data?.fullInfo;
            if (pod) {
              setSelectedNodeInfo(pod);
              if (setSelectedLink) setSelectedLink(null);
            }
          }}
          onOpenShell={(mode = 'sh') => {
            if (onOpenInteractiveShell) {
              const pod = nodes.find((n) => n.id === contextMenu.nodeId)?.data?.fullInfo;
              onOpenInteractiveShell(pod, mode);
            }
          }}
          onOpenLogs={
            onOpenLogs
              ? () => {
                  const pod = nodes.find((n) => n.id === contextMenu.nodeId)?.data?.fullInfo;
                  if (pod) onOpenLogs(pod);
                }
              : null
          }
          onStartTrace={
            onStartTrace
              ? () => {
                  const info = nodes.find((n) => n.id === contextMenu.nodeId)?.data?.fullInfo;
                  if (info) onStartTrace(info);
                }
              : null
          }
          onStartIperf={
            onStartIperf
              ? () => {
                  const info = nodes.find((n) => n.id === contextMenu.nodeId)?.data?.fullInfo;
                  if (info) onStartIperf(info);
                }
              : null
          }
          onStartTC={onStartTC ? () => onStartTC(contextMenu.nodeId, null) : null}
          interfaces={nodeInterfaces(contextMenu.nodeId)}
          onStartCapture={
            onStartCapture ? (iface) => onStartCapture(contextMenu.nodeId, iface) : null
          }
          onRestartPod={
            isBusy
              ? null
              : () => {
                  if (onRestartPod) {
                    onRestartPod(contextMenu.nodeId);
                  }
                }
          }
          onDelete={
            !isBusy
              ? () => {
                  const info = nodes.find((n) => n.id === contextMenu.nodeId)?.data?.fullInfo;
                  if (!info) return;
                  if (info.type === 'external') {
                    if (onDeleteExternal) onDeleteExternal(info);
                  } else {
                    if (onDeleteNode) onDeleteNode(info);
                  }
                }
              : null
          }
        />
      )}

      {edgeContextMenu &&
        (() => {
          const edge = edgeContextMenu.edge;
          const srcExternal = nodes.find((n) => n.id === edge.source)?.data?.type === 'external';
          const tgtExternal = nodes.find((n) => n.id === edge.target)?.data?.type === 'external';
          const srcIntf = edge.data?.localIntf;
          const tgtIntf = edge.data?.peerIntf;
          const srcInfo = nodes.find((n) => n.id === edge.source)?.data?.fullInfo;
          const tgtInfo = nodes.find((n) => n.id === edge.target)?.data?.fullInfo;
          // A test needs an address on both ends, so both must be L3. An end whose
          // driver does not provide the tool leaves the entry dimmed, naming it.
          const iperfEnds =
            onStartIperf &&
            !srcExternal &&
            !tgtExternal &&
            srcInfo?.l3capable &&
            tgtInfo?.l3capable;
          const toolNote = (info, label) =>
            info && !(info.tools || []).includes('iperf')
              ? `${info.driver || 'The driver'} does not provide it on ${label}`
              : null;
          const srcNote = toolNote(srcInfo, edgeContextMenu.sourceLabel || edge.source);
          const tgtNote = toolNote(tgtInfo, edgeContextMenu.targetLabel || edge.target);
          return (
            <EdgeContextMenu
              x={edgeContextMenu.x}
              y={edgeContextMenu.y}
              edge={edge}
              sourceLabel={edgeContextMenu.sourceLabel}
              targetLabel={edgeContextMenu.targetLabel}
              onClose={() => setEdgeContextMenu(null)}
              onOpenInfoPanel={() => {
                if (setSelectedLink) setSelectedLink(edge);
                setSelectedNodeInfo(null);
              }}
              onDelete={
                onDeleteLink && !isBusy
                  ? () => {
                      onDeleteLink(edge);
                    }
                  : null
              }
              onCaptureSource={
                onStartCapture && !srcExternal && srcIntf
                  ? () => onStartCapture(edge.source, srcIntf)
                  : null
              }
              onCaptureTarget={
                onStartCapture && !tgtExternal && tgtIntf
                  ? () => onStartCapture(edge.target, tgtIntf)
                  : null
              }
              onTCSource={
                onStartTC && !srcExternal && srcIntf ? () => onStartTC(edge.source, srcIntf) : null
              }
              onTCTarget={
                onStartTC && !tgtExternal && tgtIntf ? () => onStartTC(edge.target, tgtIntf) : null
              }
              onTCLink={
                onStartTC && !srcExternal && !tgtExternal && srcIntf
                  ? () => onStartTC(edge.source, srcIntf, { symmetric: true })
                  : null
              }
              onIperfSourceToTarget={
                iperfEnds && tgtIntf
                  ? () => onStartIperf(srcInfo, { pod: edge.target, iface: tgtIntf })
                  : null
              }
              onIperfTargetToSource={
                iperfEnds && srcIntf
                  ? () => onStartIperf(tgtInfo, { pod: edge.source, iface: srcIntf })
                  : null
              }
              iperfSourceToTargetNote={srcNote || tgtNote}
              iperfTargetToSourceNote={tgtNote || srcNote}
            />
          );
        })()}

      {interfaceContextMenu && (
        <InterfaceContextMenu
          x={interfaceContextMenu.x}
          y={interfaceContextMenu.y}
          pod={interfaceContextMenu.pod}
          iface={interfaceContextMenu.iface}
          status={interfaceContextMenu.status}
          namespace={namespace}
          apiBase={API_BASE_URL}
          onClose={() => setInterfaceContextMenu(null)}
          onToggle={() =>
            toggleLinkState(
              interfaceContextMenu.pod,
              interfaceContextMenu.iface,
              interfaceContextMenu.status
            )
          }
        />
      )}
    </div>
  );
};

export default InnerGraph;
