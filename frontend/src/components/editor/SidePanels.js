import React from 'react';
import AlertModal from '../AlertModal';
import { iconOf } from '../nodeIcons';
import { ReactComponent as SuccessIcon } from '../../assets/images/icons/success.svg';
import { ReactComponent as ErrorIcon } from '../../assets/images/icons/error.svg';
import { ReactComponent as LoadingIcon } from '../../assets/images/icons/loading.svg';
import { ReactComponent as TopologyIcon } from '../../assets/images/icons/topology.svg';
import { ReactComponent as TrashIcon } from '../../assets/images/icons/trash.svg';
import { ReactComponent as WarningIcon } from '../../assets/images/icons/warning.svg';
import { DRAW_TOOLS } from '../AnnotationToolbar';
import SidePanel from './SidePanel';
import { SelectField, TextField } from './fields';
import { changesLine, changesOf, effectsOf } from './changes';
import { gapsOf, labelOf, listed, podsOf, shapeName } from './draft';

const many = (n, one) => `${n} ${one}${n === 1 ? '' : 's'}`;

// An external network: its name on the graph and the worker's interface its
// links leave by.
export const ExternalPanel = ({ external, names, onUpdate, onDelete }) => (
  <SidePanel
    icon={<img src={iconOf({ type: 'external' }).src} alt="" />}
    title={external.name}
    actions={
      <button
        type="button"
        className="editor-icon-btn editor-icon-danger"
        title="Delete it (Del)"
        onClick={onDelete}
      >
        <TrashIcon className="app-icon" aria-hidden="true" />
      </button>
    }
  >
    <TextField
      label="Name"
      value={external.name}
      problemOf={(name) => {
        if (!name) return 'It needs a name.';
        return name !== external.name && names.has(name) ? `${name} is there already.` : '';
      }}
      onCommit={(name) => onUpdate({ name })}
    />
    <TextField
      label="Interface of the worker"
      value={external.intf}
      placeholder="as ens18"
      hint="The one the links leave by, on the worker each node runs on."
      onCommit={(intf) => onUpdate({ intf })}
    />
  </SidePanel>
);

// A note or a shape. What it looks like is set on the graph, on its own bar.
export const AnnotationPanel = ({ annotation, onDelete }) => {
  const name = shapeName(annotation);
  const Icon = DRAW_TOOLS.find(([kind]) => kind === annotation.type)[1];
  return (
    <>
      <div className="editor-side-head">
        <Icon className="app-icon" aria-hidden="true" />
        <h2>{name[0].toUpperCase() + name.slice(1)}</h2>
        <button
          type="button"
          className="editor-icon-btn editor-icon-danger"
          title={`Delete the ${name} (Del)`}
          onClick={onDelete}
        >
          <TrashIcon className="app-icon" aria-hidden="true" />
        </button>
      </div>
      <p className="dlg-hint">
        {annotation.locked
          ? 'It is locked. Unlock it on the bar over it to change it.'
          : 'Double click it to write on it. How it looks is on the bar over it.'}
      </p>
    </>
  );
};

// Several things picked at once, counts being how many of each.
export const SeveralPanel = ({ counts, onDelete }) => (
  <>
    <div className="editor-side-head">
      <h2>{listed(counts)}</h2>
      <button
        type="button"
        className="editor-icon-btn editor-icon-danger"
        title="Delete them (Del)"
        onClick={onDelete}
      >
        <TrashIcon className="app-icon" aria-hidden="true" />
      </button>
    </div>
    <p className="dlg-hint">Drag one to move them all. Pick a single one to change it.</p>
  </>
);

// With nothing picked, the lab as a whole.
export const LabPanel = ({ draft, runs, onPlacement }) => (
  <>
    <div className="editor-side-head">
      <TopologyIcon className="app-icon" aria-hidden="true" />
      <h2>Topology</h2>
    </div>
    <dl className="editor-counts">
      <div>
        <dt>Nodes</dt>
        <dd>{draft.nodes.length}</dd>
      </div>
      <div>
        <dt>Pods</dt>
        <dd>{podsOf(draft).length}</dd>
      </div>
      <div>
        <dt>Links</dt>
        <dd>{draft.links.length}</dd>
      </div>
    </dl>
    <SelectField
      label="Placement"
      value={draft.placement}
      title="How the pods are shared out among the workers"
      disabled={runs}
      hint={runs && 'A lab keeps the one it was deployed with.'}
      onCommit={onPlacement}
    >
      <option value="">Default of the platform</option>
      <option value="pack">Pack, together on few workers</option>
      <option value="spread">Spread among the workers</option>
    </SelectField>
    <p className="dlg-hint">
      Pick a node or a link to change it. What you write there is applied on Enter or on leaving its
      field, and Esc undoes it.
    </p>
  </>
);

// Few enough names to read, how many otherwise.
const NAMED = 3;

const Gap = ({ children, action, onAct }) => (
  <p className="editor-warn">
    <WarningIcon className="app-icon" aria-hidden="true" />
    <span>
      {children}{' '}
      {action && (
        <button type="button" className="editor-link-btn" onClick={onAct}>
          {action}
        </button>
      )}
    </span>
  </p>
);

const names = (list, what) =>
  list.length > NAMED ? `${list.length} ${what}` : list.map((x) => x.label).join(', ');

// What the drawing still lacks, as it is drawn, was being the lab that runs.
// None of it stops a deploy. Without its actions it is only told.
export const Gaps = ({ draft, was, onPick, onPlace }) => {
  const { alone, unplaced, outside } = gapsOf(draft, was);
  const pods = alone.map((p) => ({ id: p.name, label: labelOf(p) }));
  const nets = outside.map((e) => ({ id: e.name, label: e.name }));
  return (
    <>
      {unplaced.map(({ node, pods: left }) => (
        <Gap key={node.name} action={onPlace && 'Place'} onAct={() => onPlace(node.name)}>
          {`${names(
            left.map((label) => ({ label })),
            `replicas of ${node.name}`
          )} not on the map yet.`}
        </Gap>
      ))}
      {pods.length > 0 && (
        <Gap action={onPick && 'Show'} onAct={() => onPick(pods.map((p) => p.id))}>
          {`No link on ${names(pods, 'nodes')}.`}
        </Gap>
      )}
      {nets.length > 0 && (
        <Gap action={onPick && 'Show'} onAct={() => onPick(nets.map((e) => e.id))}>
          {`No link on ${names(nets, 'external networks')}, not deployed without one.`}
        </Gap>
      )}
    </>
  );
};

const Warnings = ({ warnings }) =>
  warnings.map((w) => (
    <p key={`${w.node} ${w.kind} ${w.file || ''}`} className="editor-warn">
      <WarningIcon className="app-icon" aria-hidden="true" />
      <span>
        {w.node && <strong>{w.node}: </strong>}
        {w.detail}
      </span>
    </p>
  ));

// Asked before every deploy, with what somebody may want to see to first.
export const DeployQuestion = ({ namespace, draft, warnings, onDeploy, onCancel }) => {
  const pods = podsOf(draft).length;
  const nodes = many(draft.nodes.length, 'node');
  const doubts = warnings.length > 0 || Object.values(gapsOf(draft)).some((g) => g.length);
  return (
    <AlertModal
      isOpen
      type="confirm"
      title={`Deploy this lab in ${namespace}?`}
      message={`${nodes}${pods > draft.nodes.length ? `, ${many(pods, 'pod')}` : ''} and ${many(draft.links.length, 'link')}.`}
      extraContent={
        doubts && (
          <div className="editor-doubts">
            <Warnings warnings={warnings} />
            <Gaps draft={draft} />
          </div>
        )
      }
      confirmText={doubts ? 'Deploy anyway' : 'Deploy'}
      cancelText="Go on editing"
      enterConfirms
      onConfirm={onDeploy}
      onCancel={onCancel}
    />
  );
};

// What an edit does to the pods that run, restarts being the ones that start
// again for the configuration taken away. onPick shows the ones that start
// again on the graph, and without it all is told in full.
const Effects = ({ pods, restarts, onPick }) => {
  const { again, lost } = effectsOf(pods, restarts);
  const starting = [...new Set(again.flatMap((a) => a.pods))];
  if (onPick) {
    if (!starting.length) return null;
    return (
      <Gap action="Show" onAct={() => onPick(starting)}>
        {`${names(
          starting.map((label) => ({ label })),
          'pods'
        )} ${starting.length === 1 ? 'starts' : 'start'} again.`}
      </Gap>
    );
  }
  return (
    <>
      {again.map(({ why, pods: starting }) => (
        <Gap key={why}>
          <strong>{starting.join(', ')}</strong>
          {` ${starting.length === 1 ? 'starts' : 'start'} again (${why}).`}
        </Gap>
      ))}
      {lost.map(({ pod, forgets }) => (
        <Gap key={pod}>
          <strong>{pod}</strong>
          {` loses from its configuration: ${forgets.join(', ')}.`}
        </Gap>
      ))}
      {again.length > 0 && (
        <p className="dlg-hint">
          The rest of their configuration is put back. What was typed in their shells is not.
        </p>
      )}
    </>
  );
};

// Asked before the lab is changed, with all that changes. removed is the
// configuration that goes, a line each.
export const ApplyQuestion = ({ namespace, draft, start, check, removed, onApply, onCancel }) => {
  const changes = changesOf(check.modify, start, removed);
  const doubts =
    check.warnings.length > 0 || Object.values(gapsOf(draft, start.draft)).some((g) => g.length);
  return (
    <AlertModal
      isOpen
      type="confirm"
      title={`Apply this to ${namespace}?`}
      message={changesLine(changes)}
      extraContent={
        <div className="editor-doubts">
          {changes.length > 0 && (
            <dl className="editor-changes">
              {changes.map(({ what, items }) => (
                <div key={what}>
                  <dt>{what}</dt>
                  <dd>
                    {items.map((item, i) => (
                      // eslint-disable-next-line react/no-array-index-key
                      <span key={`${i} ${item}`}>{item}</span>
                    ))}
                  </dd>
                </div>
              ))}
            </dl>
          )}
          <Effects pods={check.pods} restarts={check.undo?.restart} />
          {doubts && <Warnings warnings={check.warnings} />}
          {doubts && <Gaps draft={draft} was={start.draft} />}
        </div>
      }
      confirmText={doubts ? 'Apply anyway' : 'Apply'}
      cancelText="Go on editing"
      enterConfirms
      onConfirm={onApply}
      onCancel={onCancel}
    />
  );
};

// What the backend says of the lab as it is drawn, in sight whatever is
// picked, and under it what the drawing lacks. start is what the namespace has,
// removed the configuration that goes, and onPick shows pods on the graph.
export const CheckBox = ({ check, start, removed, onPick, children }) => {
  if (check.phase === 'empty') return null;
  const { runs } = start;
  const [Icon, title] = {
    checking: [LoadingIcon, 'Checking'],
    same: [SuccessIcon, 'Nothing to apply'],
    ok: [SuccessIcon, runs ? 'Ready to apply' : 'Ready to deploy'],
    wrong: [ErrorIcon, `It cannot be ${runs ? 'applied' : 'deployed'} yet`],
  }[check.phase];
  return (
    <div className={`editor-verdict editor-verdict-${check.phase}`} role="status">
      <div className="editor-verdict-head">
        <Icon
          className={`app-icon${check.phase === 'checking' ? ' dlg-spin' : ''}`}
          aria-hidden="true"
        />
        {title}
      </div>
      {check.phase === 'wrong' && <p>{check.error}</p>}
      {runs && check.told && (
        <>
          <p>{changesLine(changesOf(check.modify, start, removed))}</p>
          <Effects pods={check.pods} restarts={check.undo?.restart} onPick={onPick} />
        </>
      )}
      <Warnings warnings={check.warnings} />
      {children}
    </div>
  );
};
