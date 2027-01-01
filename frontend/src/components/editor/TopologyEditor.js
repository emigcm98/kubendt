import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Panel, ReactFlowProvider, useReactFlow } from 'reactflow';
import { API_BASE_URL } from '../../config';
import AlertModal from '../AlertModal';
import { NODE_SIZE } from '../CustomNode';
import ErrorModal from '../ErrorModal';
import LoadingOverlay from '../LoadingOverlay';
import ModeSwitch from '../ModeSwitch';
import TopologyInputModal from '../TopologyInputModal';
import { ReactComponent as CloseIcon } from '../../assets/images/icons/close.svg';
import { ReactComponent as FileIcon } from '../../assets/images/icons/file.svg';
import { ReactComponent as PlayIcon } from '../../assets/images/icons/play.svg';
import { ReactComponent as RedoIcon } from '../../assets/images/icons/redo.svg';
import { ReactComponent as TrashIcon } from '../../assets/images/icons/trash.svg';
import { ReactComponent as UndoIcon } from '../../assets/images/icons/undo.svg';
import {
  EXTERNAL,
  addAnnotation,
  addExternal,
  addLink,
  addNode,
  annotationOf,
  deletable,
  driverNamed,
  driverOf,
  duplicateNode,
  emptyDraft,
  endProblem,
  externalNamed,
  fromTopology,
  gapsOf,
  isEmpty,
  keepsRows,
  labelOf,
  linksPast,
  lossOf,
  markRows,
  moveTo,
  nameOfPicked,
  nextName,
  nodeOfPod,
  orderAnnotation,
  pickedOn,
  placeMissing,
  podsOf,
  remove,
  replicasOf,
  rowsOf,
  startOf,
  takenOf,
  toTopology,
  typeOf,
  unplacedOf,
  updateAnnotation,
  updateExternal,
  updateLink,
  updateNode,
  wantedOf,
  withPlaces,
} from './draft';
import { LinkOffer, LooseCable } from './Cable';
import EditorCanvas from './EditorCanvas';
import { PointerGhost } from './Ghost';
import LinkPanel from './LinkPanel';
import NodePanel from './NodePanel';
import Palette from './Palette';
import { removedOf, standingOf } from './rows';
import {
  AnnotationPanel,
  ApplyQuestion,
  CheckBox,
  DeployQuestion,
  ExternalPanel,
  Gaps,
  LabPanel,
  SeveralPanel,
} from './SidePanels';
import { ANNOTATION_PREFIX, isAnnotationId } from '../useLayout';
import { useApply } from './useApply';
import { useCatalogue } from './useCatalogue';
import { useCheck } from './useCheck';
import { dropDraft, useDraft } from './useDraft';
import { useEdit } from './useEdit';
import './editor.css';

const NOTHING = { ids: [], links: [] };
const FREE_STEP = NODE_SIZE * 1.6;

// The first spot free of nodes, in rings around a point.
const freeSpot = (draft, at) => {
  const taken = Object.values(draft.positions);
  const free = (p) => taken.every((q) => Math.hypot(p.x - q.x, p.y - q.y) >= NODE_SIZE * 1.4);
  if (free(at)) return at;
  for (let ring = 1; ; ring += 1) {
    const around = 8 * ring;
    for (let i = 0; i < around; i += 1) {
      const a = (2 * Math.PI * i) / around;
      const p = {
        x: at.x + ring * FREE_STEP * Math.cos(a),
        y: at.y + ring * FREE_STEP * Math.sin(a),
      };
      if (free(p)) return p;
    }
  }
};

const centred = (p) => ({ x: p.x - NODE_SIZE / 2, y: p.y - NODE_SIZE / 2 });
const isThere = (draft, id) => !!nodeOfPod(draft, id) || !!externalNamed(draft, id);

// Whether a key is meant for a field or a dialog and not for the drawing.
const typing = (e) =>
  /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName) ||
  e.target.isContentEditable ||
  !!document.querySelector('.dlg-overlay');

const read = async (path) => {
  const res = await fetch(`${API_BASE_URL}${path}`);
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new Error(data?.error || `HTTP ${res.status}`);
  return data;
};

// The topology the namespace has now, with its layout, and the configuration
// applied on its pods.
const readLab = (namespace) =>
  Promise.all([
    read(`/network/get-network/${namespace}?layout=true`),
    read(`/drivers/history/${namespace}`),
  ]);

// A lab as the graph shows it, what was moved or drawn there and not saved
// included.
const asSeen = ({ draft }, { positions, moved, annotations }) => ({
  ...draft,
  positions: moved
    ? Object.fromEntries(Object.entries(draft.positions).map(([id, p]) => [id, positions[id] || p]))
    : draft.positions,
  annotations: annotations || draft.annotations,
});

const Editor = ({
  namespace,
  outside,
  configurable = true,
  seen,
  onLeave,
  onDeploy,
  onApplied,
}) => {
  const catalogue = useCatalogue(namespace);
  const { drivers, images, kinds } = catalogue;
  const edit = useEdit(namespace);
  const {
    draft,
    current,
    change,
    undo,
    redo,
    canUndo,
    canRedo,
    start,
    open,
    adopt,
    changed,
    strange,
  } = useDraft(namespace);
  const runs = !!start?.runs;
  const running = useMemo(
    () => new Set(runs ? podsOf(start.draft).map((p) => p.name) : []),
    [runs, start]
  );
  const wanted = useMemo(() => start && wantedOf(draft, start), [draft, start]);
  // The rows of the pods' configuration that go with the next Apply, none
  // where the namespace has configuring turned off.
  const taking = useMemo(
    () => (configurable ? takenOf(draft, start, drivers) : []),
    [configurable, draft, start, drivers]
  );
  const { applying, step, failure, apply, forget } = useApply(namespace, edit);
  const { fitView, screenToFlowPosition } = useReactFlow();

  // What the namespace has is read with the edit open, so nobody changes it
  // after. seen is read once, the graph is not there any more.
  const [unread, setUnread] = useState('');
  const [reading, setReading] = useState(0);
  const [picked, setPicked] = useState(NOTHING);
  const toPick = useRef(seen?.picked);
  // The pod whose configuration opens unfolded, the one Operate sent here for it.
  const unfolded = useRef(seen?.picked?.section === 'configuration' ? seen.picked.node : null);
  const readAgain = useCallback(() => setReading((n) => n + 1), []);
  // Whether the lab read next is another because of what was applied from here,
  // which is so of all that changes it while the edit is held.
  const ours = useRef(false);
  const readOurs = useCallback(() => {
    ours.current = true;
    readAgain();
  }, [readAgain]);
  const check = useCheck(namespace, wanted, start, outside, readOurs, taking);
  const { loaded } = catalogue;
  useEffect(() => {
    if (edit.phase !== 'open' || !loaded) return undefined;
    let over = false;
    setUnread('');
    readLab(namespace).then(
      ([topology, history]) => {
        if (over) return;
        // What has no place saved is where the graph has it, and a change if
        // somebody put it there.
        const lab = {
          ...startOf(
            topology,
            drivers,
            seen?.moved ? {} : seen?.positions,
            history?.operations || []
          ),
          // What is applied is not taken away where configuring is off.
          fixed: !configurable,
        };
        open(lab, lab.runs && seen ? asSeen(lab, seen) : lab.draft);
        if (ours.current) adopt();
        ours.current = false;
        if (toPick.current) setPicked(pickedOn(current(), toPick.current));
        toPick.current = null;
      },
      (err) => !over && setUnread(err.message)
    );
    return () => {
      over = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [namespace, edit.phase, loaded, reading, open, adopt, configurable]);

  // The link being made: waiting for its first node, from a node to the pointer,
  // or between two and waiting for its kind, with where the second was clicked.
  const [cable, setCable] = useState(null);
  // The node whose replicas are being put on the map.
  const [placing, setPlacing] = useState(null);
  // The kind of annotation the next drag draws, and the note just drawn, which
  // opens to be written on.
  const [drawing, setDrawing] = useState(null);
  const [writing, setWriting] = useState(null);
  // A question about a delete, {title, lines, act}.
  const [asking, setAsking] = useState(null);
  const [asJson, setAsJson] = useState(false);
  const [notice, setNotice] = useState('');
  // Whether the deploy or the change is being asked about, whether a deploy
  // goes, and whether it is left with something not applied.
  const [confirming, setConfirming] = useState(false);
  const [deploying, setDeploying] = useState(false);
  const [leaving, setLeaving] = useState(false);

  // An undo may take away what was picked.
  const selection = useMemo(() => {
    const there = new Set([
      ...podsOf(draft).map((p) => p.name),
      ...draft.externals.map((e) => e.name),
      ...draft.annotations.map((a) => ANNOTATION_PREFIX + a.id),
    ]);
    const keys = new Set(draft.links.map((l) => l.key));
    const ids = picked.ids.filter((id) => there.has(id));
    const links = picked.links.filter((k) => keys.has(k));
    const whole = ids.length === picked.ids.length && links.length === picked.links.length;
    return whole ? picked : { ids, links };
  }, [picked, draft]);

  const context = useMemo(() => ({ drivers, images }), [drivers, images]);

  // Only one of these gestures goes on at a time, and it ends when what it is
  // about goes away.
  const cableEnds = [cable?.from, cable?.to].filter(Boolean);
  const cabling = cable && cableEnds.every((id) => isThere(draft, id)) ? cable : null;
  const placingNode = placing && draft.nodes.find((n) => n.name === placing);
  const nextPod = placingNode ? unplacedOf(draft, placingNode)[0] : null;
  const mode = cabling ? 'link' : nextPod ? 'place' : drawing ? 'draw' : 'select';
  useEffect(() => {
    if (cable && !cabling) setCable(null);
    if (placing && !nextPod) setPlacing(null);
  }, [cable, cabling, placing, nextPod]);
  const settle = useCallback(() => {
    setCable(null);
    setPlacing(null);
    setDrawing(null);
    setNotice('');
  }, []);
  useEffect(() => {
    if (!notice) return undefined;
    const timer = setTimeout(() => setNotice(''), 6000);
    return () => clearTimeout(timer);
  }, [notice]);

  const add = (what, at) => {
    const { draft: next, id } =
      what === EXTERNAL
        ? addExternal(current(), at)
        : addNode(current(), driverNamed(drivers, what), at, context);
    change(next);
    setPicked({ ids: [id], links: [] });
    settle();
  };
  const addSomewhere = (what) => {
    const box = document.querySelector('.editor-canvas').getBoundingClientRect();
    const middle = screenToFlowPosition({ x: box.x + box.width / 2, y: box.y + box.height / 2 });
    add(what, freeSpot(current(), centred(middle)));
  };
  const faceOf = (what) => {
    const driver = what === EXTERNAL ? null : driverNamed(drivers, what);
    return { label: nextName(current(), driver), type: driver ? driver.type : EXTERNAL };
  };

  // A tool picked leaves nothing selected, or the bar of an annotation would hang
  // over what is drawn.
  const pickDrawTool = (kind) => {
    settle();
    if (kind === drawing) return;
    setPicked(NOTHING);
    setDrawing(kind);
  };
  const draw = (kind, rect) => {
    const { draft: next, id } = addAnnotation(current(), kind, rect);
    change(next);
    setPicked({ ids: [id], links: [] });
    if (kind === 'note') setWriting(id);
    settle();
  };

  // The first node of a link, or none yet to wait for its click.
  const startCable = useCallback(
    (id) => {
      const problem = id ? endProblem(current(), id, drivers) : '';
      settle();
      setNotice(problem);
      if (problem) return;
      setPicked((was) => ({ ...was, ids: was.ids.filter((i) => !isAnnotationId(i)) }));
      setCable({ from: id || null });
    },
    [current, drivers, settle]
  );
  const clickNode = (id, e) => {
    if (!cabling || cabling.to || id === cabling.from) return;
    if (!cabling.from) {
      startCable(id);
      return;
    }
    const { problem } = addLink(current(), cabling.from, id, drivers);
    setNotice(problem || '');
    if (!problem) setCable({ ...cabling, to: id, at: { x: e.clientX, y: e.clientY } });
  };
  const clickGround = (e) => {
    if (nextPod) {
      const at = centred(screenToFlowPosition({ x: e.clientX, y: e.clientY }));
      change((d) => moveTo(d, { [nextPod]: at }));
    } else if (cabling && !cabling.to) {
      settle();
    }
  };
  const offered = useMemo(
    () =>
      cabling?.to ? addLink(draft, cabling.from, cabling.to, drivers).draft.links.at(-1) : null,
    [cabling, draft, drivers]
  );
  const keepLink = (kind) => {
    const { draft: next, key } = addLink(current(), cabling.from, cabling.to, drivers);
    settle();
    if (!key) return;
    change(kind ? updateLink(next, key, { kind }) : next);
    setPicked({ ids: [], links: [key] });
  };
  const called = (id) => {
    const node = nodeOfPod(draft, id);
    return node ? labelOf({ name: id, node }) : id;
  };

  // Asks first when something goes that was not picked, or that somebody wrote.
  const orAsk = useCallback((title, lines, act) => {
    if (lines.length) setAsking({ title, lines, act });
    else act();
  }, []);
  const removeThese = useCallback(
    (these) => {
      const going = deletable(current(), these);
      if (!going.ids.length && !going.links.length) {
        if (these.ids.length) setNotice('It is locked. Unlock it to delete it.');
        return;
      }
      orAsk(`Delete ${nameOfPicked(current(), going)}?`, lossOf(current(), going, context), () => {
        change((d) => remove(d, going));
        setPicked(NOTHING);
      });
    },
    [change, current, context, orAsk]
  );
  const removePicked = useCallback(() => removeThese(selection), [removeThese, selection]);
  // What the bar, the text and the resizer of an annotation do.
  const shapes = useMemo(
    () => ({
      onChange: (id, { autoEdit, ...patch }) => {
        if (autoEdit === false) setWriting(null);
        change((d) => updateAnnotation(d, id, patch));
      },
      onReorder: (id, where) => change((d) => orderAnnotation(d, id, where)),
      onDelete: (id) => removeThese({ ids: [id], links: [] }),
    }),
    [change, removeThese]
  );
  // Answers false while it waits for an answer, and the field shows what there
  // is.
  const updatePicked = (node, patch, index) => {
    const lost = patch.replicas ? linksPast(current(), node, patch.replicas) : 0;
    const act = () => {
      change((d) => updateNode(d, node.name, patch, context));
      if (patch.name) setPicked({ ids: [`${patch.name}-${index}`], links: [] });
      // The replica picked may be one that goes.
      if (patch.replicas <= index) setPicked({ ids: [`${node.name}-0`], links: [] });
      if (patch.replicas > replicasOf(node)) {
        settle();
        setPlacing(node.name);
      }
    };
    orAsk(
      `Leave ${node.name} with ${patch.replicas === 1 ? 'one replica' : `${patch.replicas} replicas`}?`,
      lost
        ? [`The replicas that go take ${lost === 1 ? 'a link' : `${lost} links`} with them.`]
        : [],
      act
    );
    return !lost;
  };

  // The one node picked, to start a link from.
  const onlyNode =
    selection.ids.length === 1 && !isAnnotationId(selection.ids[0]) ? selection.ids[0] : null;
  const busy =
    asJson ||
    confirming ||
    deploying ||
    leaving ||
    applying ||
    !!failure ||
    !!asking ||
    strange ||
    edit.phase !== 'open';
  useEffect(() => {
    if (busy) return undefined;
    const onKey = (e) => {
      if (typing(e)) return;
      const command = e.ctrlKey || e.metaKey;
      const key = e.key.toLowerCase();
      // A link being made takes only its own keys.
      if (cabling && (key !== 'escape' || cabling.to)) return;
      if (command && key === 'z') (e.shiftKey ? redo : undo)();
      else if (command && key === 'y') redo();
      else if (command || e.altKey) return;
      else if (key === 'delete' || key === 'backspace') removePicked();
      else if (key === 'l') startCable(onlyNode);
      else if (key === 'escape') {
        if (mode === 'select') setPicked(NOTHING);
        settle();
      } else return;
      e.preventDefault();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [busy, undo, redo, removePicked, startCable, settle, cabling, mode, onlyNode]);

  // The lab may have become what is drawn without being told the same way.
  const pending = runs && changed && check.phase !== 'same';
  const leave = async () => {
    if (runs && check.phase === 'same') dropDraft(namespace);
    await edit.finish();
    onLeave();
  };
  const deploy = async () => {
    setConfirming(false);
    setDeploying(true);
    // The deploy takes the namespace itself, so the edit ends first.
    await edit.finish();
    // What nobody put on the map gets a place beside the rest.
    onDeploy(toTopology(placeMissing(current(), drivers)));
  };
  // A change is sent from here, so what does not go through is still drawn.
  // plan is the modify, none when the topology stays, and the undo of the
  // configuration taken away.
  const applyThis = async (plan, again) => {
    setConfirming(false);
    const done = await apply(plan, again);
    if (done) {
      dropDraft(namespace);
      await edit.finish();
      onApplied(done);
    } else if (done === null) {
      // Part of it may be in, so what is left is asked again.
      readOurs();
    }
  };

  // Picks some of what is drawn and brings it into view.
  const show = (ids) => {
    settle();
    setPicked({ ids, links: [] });
    fitView({
      nodes: ids.map((id) => ({ id })),
      padding: 0.4,
      maxZoom: 1.5,
      duration: 400,
    });
  };

  const one = selection.ids.length + selection.links.length === 1;
  const node = one && selection.ids.length ? nodeOfPod(draft, selection.ids[0]) : null;
  const external = one && selection.ids.length ? externalNamed(draft, selection.ids[0]) : null;
  const annotation = one && selection.ids.length ? annotationOf(draft, selection.ids[0]) : null;
  const link = one ? draft.links.find((l) => l.key === selection.links[0]) : null;

  // How the graph calls a pod, and the driver its configuration was applied with.
  const calledOf = (pod) => {
    const of = nodeOfPod(start.draft, pod);
    return of ? labelOf({ name: pod, node: of }) : pod;
  };
  const driverRunning = (pod) => driverOf(drivers, nodeOfPod(start.draft, pod));
  const removed = useMemo(
    () => (start && check.undo ? removedOf(check.undo, start.rows, driverRunning, calledOf) : []),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [check.undo, start, drivers]
  );

  const panel = () => {
    if (node) {
      const pod = selection.ids[0];
      const index = Number(pod.slice(node.name.length + 1));
      const applied = running.has(pod) ? rowsOf(start, pod) : null;
      return (
        <NodePanel
          key={draft.nodes.indexOf(node)}
          namespace={namespace}
          draft={draft}
          node={node}
          running={running.has(`${node.name}-0`)}
          catalogue={catalogue}
          configuration={
            applied && {
              pod,
              called: labelOf({ name: pod, node }),
              several: replicasOf(node) > 1,
              rows: applied.rows,
              ofLinks: applied.ofLinks,
              driver: driverRunning(pod),
              kept: keepsRows(draft, start, pod, drivers),
              off: !configurable,
              standing: standingOf(pod, applied.rows, taking, check.undo),
              open: unfolded.current === pod,
              onTake: (rows, on) =>
                change((d) =>
                  markRows(
                    d,
                    rows.map((r) => ({ pod, id: r.id })),
                    on
                  )
                ),
            }
          }
          headers={edit.headers}
          onUpdate={(patch) => updatePicked(node, patch, index)}
          onDuplicate={() => {
            const copy = duplicateNode(current(), node.name);
            change(copy.draft);
            setPicked({ ids: [copy.id], links: [] });
          }}
          onDelete={removePicked}
        />
      );
    }
    if (external) {
      return (
        <ExternalPanel
          external={external}
          names={
            new Set([
              ...podsOf(draft).map((p) => p.name),
              ...draft.nodes.map((n) => n.name),
              ...draft.externals.map((e) => e.name),
            ])
          }
          onUpdate={(patch) => {
            change((d) => updateExternal(d, external.name, patch));
            if (patch.name) setPicked({ ids: [patch.name], links: [] });
          }}
          onDelete={removePicked}
        />
      );
    }
    if (annotation) return <AnnotationPanel annotation={annotation} onDelete={removePicked} />;
    if (link) {
      return (
        <LinkPanel
          key={link.key}
          draft={draft}
          link={link}
          catalogue={catalogue}
          onUpdate={(patch) => change((d) => updateLink(d, link.key, patch))}
          onDelete={removePicked}
        />
      );
    }
    if (selection.ids.length + selection.links.length > 1) {
      return (
        <SeveralPanel
          counts={[
            [selection.ids.filter((id) => !isAnnotationId(id)).length, 'node'],
            [selection.links.length, 'link'],
            [selection.ids.filter(isAnnotationId).length, 'annotation'],
          ]}
          onDelete={removePicked}
        />
      );
    }
    return (
      <LabPanel
        draft={draft}
        runs={runs}
        onPlacement={(placement) => change((d) => ({ ...d, placement }))}
      />
    );
  };

  // What keeps the editor from opening, or from going on.
  const gates = (
    <>
      <AlertModal
        isOpen={edit.phase === 'refused'}
        type="confirm"
        title="This lab cannot be edited now"
        message={edit.error}
        confirmText="Try again"
        cancelText="Leave"
        onConfirm={edit.retry}
        onCancel={leave}
      />
      <AlertModal
        isOpen={edit.phase === 'lost'}
        type="confirm"
        title="The edit is over"
        message="Someone ended it, or this window went too long without a word from it. The draft is still here."
        confirmText="Go on editing"
        cancelText="Leave"
        onConfirm={edit.retry}
        onCancel={leave}
      />
      <AlertModal
        isOpen={edit.phase === 'open' && !!unread}
        type="confirm"
        title="The lab could not be read"
        message={unread}
        confirmText="Try again"
        cancelText="Leave"
        onConfirm={readAgain}
        onCancel={leave}
      />
      <AlertModal
        isOpen={edit.phase === 'open' && strange}
        type="confirm"
        title="The lab changed since this draft"
        message="Start from the lab as it is now, or go on with the draft, which takes the lab to what is drawn and undoes what changed since."
        confirmText="Start from the lab"
        cancelText="Go on with the draft"
        onConfirm={() => {
          change(start.draft);
          adopt();
        }}
        onCancel={adopt}
      />
    </>
  );

  const modeSwitch = (
    <ModeSwitch
      mode="edit"
      title={
        pending || (!runs && !isEmpty(draft))
          ? 'Leave the editor, what is drawn stays in this browser'
          : 'Leave the editor'
      }
      onSwitch={() => (pending ? setLeaving(true) : leave())}
    />
  );

  // Without the drivers a draft would show every node as a host.
  if (!loaded || !start) {
    return (
      <div className="editor">
        <div className="editor-left">{modeSwitch}</div>
        {edit.phase !== 'refused' && !unread && (
          <LoadingOverlay message="Opening the editor..." withBackdrop={false} />
        )}
        {gates}
      </div>
    );
  }

  return (
    <div className="editor" inert={applying}>
      <div className="editor-left">
        {modeSwitch}
        <Palette
          drivers={drivers}
          outside={outside}
          faceOf={faceOf}
          onAdd={addSomewhere}
          onDrop={(what, at) => add(what, centred(screenToFlowPosition(at)))}
        />
      </div>
      <EditorCanvas
        draft={draft}
        running={running}
        drivers={drivers}
        kinds={kinds}
        selection={selection}
        onSelect={setPicked}
        onChange={change}
        mode={mode}
        from={cabling?.from}
        offered={offered}
        onNode={clickNode}
        onNodeDouble={(id) => mode === 'select' && startCable(id)}
        onGround={clickGround}
        drawing={mode === 'draw' ? drawing : null}
        onDrawTool={pickDrawTool}
        onDraw={draw}
        writing={writing}
        shapes={shapes}
        onLinkTool={() => (cabling ? settle() : startCable(onlyNode))}
      >
        <div className="topbar">
          <div className="topbar-group" role="group" aria-label="Draft">
            <button
              type="button"
              className="topbar-btn topbar-btn-primary"
              disabled={check.phase !== 'ok' || busy}
              title={
                check.phase === 'wrong'
                  ? 'Something is missing, see the check'
                  : runs
                    ? 'See what changes and apply it to the lab'
                    : 'Deploy this lab'
              }
              onClick={() => setConfirming(true)}
            >
              <PlayIcon className="app-icon" aria-hidden="true" />
              {runs ? 'Apply' : 'Deploy'}
            </button>
            <span className="topbar-sep" aria-hidden="true" />
            <button
              type="button"
              className="topbar-btn"
              disabled={!canUndo}
              title="Undo (Ctrl+Z)"
              aria-label="Undo"
              onClick={undo}
            >
              <UndoIcon className="app-icon" aria-hidden="true" />
            </button>
            <button
              type="button"
              className="topbar-btn"
              disabled={!canRedo}
              title="Redo (Ctrl+Shift+Z)"
              aria-label="Redo"
              onClick={redo}
            >
              <RedoIcon className="app-icon" aria-hidden="true" />
            </button>
            <span className="topbar-sep" aria-hidden="true" />
            <button
              type="button"
              className="topbar-btn"
              title="The draft as a topology JSON, to read, change or paste another"
              onClick={() => setAsJson(true)}
            >
              <FileIcon className="app-icon" aria-hidden="true" />
              JSON
            </button>
            <button
              type="button"
              className="topbar-btn topbar-btn-danger"
              disabled={runs ? !changed : isEmpty(draft)}
              title={
                runs
                  ? 'Back to the lab as it is, undo brings the changes back'
                  : 'Take everything away, undo brings it back'
              }
              onClick={() =>
                setAsking({
                  title: runs ? 'Discard the changes?' : 'Clear the draft?',
                  lines: [runs ? 'The lab is drawn as it is now.' : 'All that is drawn goes.'],
                  verb: runs ? 'Discard' : 'Clear',
                  act: () => change(runs ? start.draft : emptyDraft()),
                })
              }
            >
              <TrashIcon className="app-icon" aria-hidden="true" />
              {runs ? 'Discard' : 'Clear'}
            </button>
          </div>
        </div>
        {isEmpty(draft) && mode !== 'draw' && (
          <div className="empty-topology" role="status">
            <h3>Nothing drawn yet</h3>
            <p>Drag a node here from the left, or click it. Double click one to link it.</p>
          </div>
        )}
        {mode === 'select' && gapsOf(draft, start.draft).alone.length > 0 && (
          <Panel position="top-center" className="graph-selection-chip editor-tip">
            Double click a node to link it to another
          </Panel>
        )}
        {mode === 'link' && !cabling.to && (
          <Panel position="top-center" className="graph-selection-chip">
            <span>
              {cabling.from
                ? `From ${called(cabling.from)}: click the node at the other end`
                : 'Click the node the link starts at'}
              <span className="graph-selection-hint"> · Esc to stop</span>
            </span>
            <button type="button" title="Stop" onClick={settle}>
              <CloseIcon className="app-icon" aria-hidden="true" />
            </button>
          </Panel>
        )}
        {mode === 'place' && (
          <Panel position="top-center" className="graph-selection-chip">
            <span>
              {`Click where ${nextPod} goes`}
              <span className="graph-selection-hint">
                {` · ${unplacedOf(draft, placingNode).length} to go`}
              </span>
            </span>
            <button
              type="button"
              className="editor-chip-btn"
              onClick={() => {
                change((d) => placeMissing(d, drivers));
                setTimeout(() => fitView({ padding: 0.25, maxZoom: 1.5, duration: 400 }), 100);
              }}
            >
              Place the rest for me
            </button>
            <button type="button" title="Leave them for later (Esc)" onClick={settle}>
              <CloseIcon className="app-icon" aria-hidden="true" />
            </button>
          </Panel>
        )}
        {cabling?.from && !cabling.to && <LooseCable from={draft.positions[cabling.from]} />}
        {offered && (
          <LinkOffer
            title={`${called(cabling.from)} to ${called(cabling.to)}`}
            kinds={
              catalogue.kindsTaken && !cableEnds.some((id) => externalNamed(draft, id))
                ? kinds
                : null
            }
            at={cabling.at}
            onKeep={keepLink}
            onDrop={settle}
          />
        )}
        {nextPod && (
          <PointerGhost
            face={{
              label: nextPod,
              type: typeOf(drivers, placingNode),
              icon: placingNode.icon,
            }}
          />
        )}
        {notice && (
          <div className="editor-notice" role="alert">
            {notice}
          </div>
        )}
      </EditorCanvas>
      <aside className="editor-side" aria-label="What is picked">
        <div className="editor-side-body">{panel()}</div>
        <CheckBox check={check} start={start} removed={removed} onPick={show}>
          <Gaps
            draft={draft}
            was={start.draft}
            onPick={show}
            onPlace={(name) => {
              settle();
              setPlacing(name);
            }}
          />
        </CheckBox>
      </aside>

      <TopologyInputModal
        isOpen={asJson}
        title="Draft as JSON"
        icon={FileIcon}
        description={`The topology as it would be ${runs ? 'once applied' : 'deployed'}. What is written here takes the place of the draft.`}
        confirmLabel="Use it"
        initialText={isEmpty(draft) ? '' : JSON.stringify(toTopology(draft), null, 2)}
        semanticValidator={(json) => fromTopology(json, drivers)}
        onClose={() => setAsJson(false)}
        onSubmit={(json) => {
          // The configuration to take away is no part of a topology, and stays.
          change((d) => ({ ...fromTopology(json, drivers), removed: d.removed }));
          setPicked(NOTHING);
          setAsJson(false);
          setTimeout(() => fitView({ padding: 0.25, maxZoom: 1.5, duration: 400 }), 100);
        }}
      />
      {confirming && runs && (
        <ApplyQuestion
          namespace={namespace}
          draft={draft}
          start={start}
          check={check}
          removed={removed}
          onApply={() =>
            applyThis({
              modify: check.same ? null : withPlaces(check.modify, current(), drivers),
              undo: check.undo,
            })
          }
          onCancel={() => setConfirming(false)}
        />
      )}
      {confirming && !runs && (
        <DeployQuestion
          namespace={namespace}
          draft={draft}
          warnings={check.warnings}
          onDeploy={deploy}
          onCancel={() => setConfirming(false)}
        />
      )}
      <AlertModal
        isOpen={!!asking}
        type="warning"
        title={asking?.title}
        message={asking && [...asking.lines, 'Undo brings it back.'].join(' ')}
        danger
        dangerNote=""
        enterConfirms
        confirmText={asking?.verb || 'Delete'}
        onConfirm={() => {
          asking.act();
          setAsking(null);
        }}
        onCancel={() => setAsking(null)}
      />
      <AlertModal
        isOpen={leaving}
        type="confirm"
        title="Leave without applying?"
        message="The lab stays as it is. What you changed is kept in this browser, and Edit opens it again."
        confirmText="Leave"
        cancelText="Go on editing"
        onConfirm={() => {
          setLeaving(false);
          leave();
        }}
        onCancel={() => setLeaving(false)}
      />
      <ErrorModal
        isOpen={!!failure && !failure.needsMeshnet}
        title={failure?.title}
        details={failure?.error}
        note={failure?.logs}
        // A node that does not take an undo is left without the row by
        // starting again.
        action={
          failure?.refused?.length
            ? {
                label:
                  failure.refused.length === 1
                    ? 'Take it away with a restart'
                    : 'Take them away with a restart',
                onClick: () => {
                  change((d) => markRows(d, failure.refused, true, true));
                  forget();
                },
              }
            : null
        }
        onClose={forget}
      />
      <AlertModal
        isOpen={!!failure?.needsMeshnet}
        type="confirm"
        title="Meshnet not detected"
        message="The Meshnet CNI dataplane was not found in this cluster. This change creates or restarts pods that will not come up correctly wired until Meshnet is running. Apply anyway?"
        confirmText="Apply anyway"
        onConfirm={() => applyThis(failure.plan, { force: true, done: failure.done })}
        onCancel={forget}
      />
      {gates}
      {applying && <LoadingOverlay variant="modify" message={step} />}
    </div>
  );
};

// Where a lab is drawn, before anything of it exists or over the one that runs.
// outside says whether its nodes may link to the external network,
// configurable whether what is applied on them may be taken away, seen how the
// graph showed the lab, {positions, moved, annotations}, the last two what was
// not saved. onDeploy gets the topology once the edit is over, and onApplied
// what the backend answered to a change of a lab that runs.
const TopologyEditor = (props) => (
  <ReactFlowProvider>
    <Editor {...props} />
  </ReactFlowProvider>
);

export default TopologyEditor;
