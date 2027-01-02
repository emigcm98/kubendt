import React, { useState } from 'react';
import { ReactComponent as EyeIcon } from '../../assets/images/icons/eye.svg';
import { ReactComponent as TrashIcon } from '../../assets/images/icons/trash.svg';
import { ReactComponent as UndoIcon } from '../../assets/images/icons/undo.svg';
import { CONFIGURATION_OFF } from '../useNamespaceAccess';
import { groupsOf, actionLabel, namesOf } from './rows';

// Where what is listed here comes from: the editor takes it away and adds none.
const LOADED = 'is loaded from Operate, with Load network conf.';

const shown = (value) => (typeof value === 'object' ? JSON.stringify(value) : String(value));

// What a row says of itself past its line: its parameters, what it runs and
// how it is taken away.
const More = ({ row, driver }) => {
  const params = Object.entries(row.action || {}).filter(
    ([key, value]) => key !== 'type' && value !== '' && value != null
  );
  return (
    <div className="editor-conf-more">
      {params.length > 0 && (
        <dl>
          {params.map(([key, value]) => (
            <div key={key}>
              <dt>{key}</dt>
              <dd>{shown(value)}</dd>
            </div>
          ))}
        </dl>
      )}
      {(row.commands || []).map((command, i) => (
        // eslint-disable-next-line react/no-array-index-key
        <code key={i}>{command}</code>
      ))}
      <p className="dlg-hint">
        {row.undo
          ? `Taken away with ${actionLabel({ action_type: row.undo.type }, driver)}.`
          : 'Nothing undoes it. Taking it away starts the pod again without it.'}
      </p>
    </div>
  );
};

const Row = ({ row, driver, state, said, kept, onTake }) => {
  const [open, setOpen] = useState(false);
  const label = actionLabel(row, driver);
  const names = namesOf(row.action);
  return (
    <li className={`editor-conf-row${state ? ' editor-conf-gone' : ''}`}>
      <div className="editor-conf-line">
        <div className="editor-conf-text">
          <span className="editor-conf-label">{label}</span>
          {names && (
            <span className="editor-conf-names" title={names}>
              {names}
            </span>
          )}
        </div>
        <button
          type="button"
          className="editor-icon-btn"
          title={open ? 'Hide what it runs' : 'What it runs'}
          aria-label={`What ${label} ${names} runs`}
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          <EyeIcon className="app-icon" aria-hidden="true" />
        </button>
        {kept && !state && (
          <button
            type="button"
            className="editor-icon-btn editor-icon-danger"
            title="Take it away from the node"
            aria-label={`Take away ${label} ${names}`}
            onClick={() => onTake([row], true)}
          >
            <TrashIcon className="app-icon" aria-hidden="true" />
          </button>
        )}
        {kept && state?.asked && (
          <button
            type="button"
            className="editor-icon-btn"
            title="Keep it"
            aria-label={`Keep ${label} ${names}`}
            onClick={() => onTake([row], false)}
          >
            <UndoIcon className="app-icon" aria-hidden="true" />
          </button>
        )}
      </div>
      {state && (
        <p className={`editor-conf-note${state.restart ? ' editor-conf-restarts' : ''}`}>{said}</p>
      )}
      {open && <More row={row} driver={driver} />}
    </li>
  );
};

// The configuration applied on a pod that runs, by capability, and what of it
// goes with the next Apply. rows is its history without the shaping of its
// links, which are ofLinks, and standing how each row stands with the draft, by
// its id. kept says the pod keeps its configuration in the draft: with another
// driver it starts with none. off says the namespace has configuring turned
// off, and the rows are only read. onTake marks rows to go, or keeps them.
const Configuration = ({
  pod,
  called,
  several,
  rows,
  ofLinks,
  driver,
  kept,
  off = false,
  standing,
  open,
  onTake,
}) => {
  const taken = kept && !off;
  const going = off ? 0 : rows.filter((r) => standing.has(r.id)).length;
  const byId = new Map(rows.map((r) => [r.id, r]));
  const saidOf = (row) => {
    const state = standing.get(row.id);
    if (!state) return '';
    if (!state.asked) {
      const by = byId.get(state.by);
      return `Goes with ${by ? actionLabel(by, driver) : 'another'}.`;
    }
    return state.restart ? `Goes on Apply, ${called} starts again.` : 'Goes on Apply.';
  };
  return (
    <details className="editor-more editor-conf" open={open || undefined}>
      <summary>
        {several ? `Configuration of ${pod}` : 'Configuration'}
        <span>
          {rows.length > 0 && ` · ${rows.length}`}
          {going > 0 && `, ${going} going`}
        </span>
      </summary>
      {rows.length === 0 && (
        <p className="dlg-hint">
          {off
            ? `Nothing applied on it. ${CONFIGURATION_OFF}.`
            : `Nothing applied on it. Configuration ${LOADED}`}
        </p>
      )}
      {off && rows.length > 0 && (
        <p className="dlg-hint">{`${CONFIGURATION_OFF}. What is applied stays as it is.`}</p>
      )}
      {!kept && !off && rows.length > 0 && (
        <p className="dlg-hint">With another driver it starts with none of this.</p>
      )}
      {groupsOf(rows, driver).map((group) => {
        const free = group.entries.filter((r) => !standing.has(r.id));
        const asked = group.entries.filter((r) => standing.get(r.id)?.asked);
        return (
          <section key={group.id} className="editor-conf-group" aria-label={group.label}>
            <div className="editor-conf-head">
              <span>{group.label}</span>
              {taken && group.entries.length > 1 && (free.length > 0 || asked.length > 0) && (
                <button
                  type="button"
                  className="editor-link-btn"
                  onClick={() => (free.length ? onTake(free, true) : onTake(asked, false))}
                >
                  {free.length ? 'Take all away' : 'Keep all'}
                </button>
              )}
            </div>
            <ul>
              {group.entries.map((row) => (
                <Row
                  key={row.id}
                  row={row}
                  driver={driver}
                  state={taken ? standing.get(row.id) : null}
                  said={saidOf(row)}
                  kept={taken}
                  onTake={onTake}
                />
              ))}
            </ul>
          </section>
        );
      })}
      {rows.length > 0 && !off && <p className="dlg-hint">{`More ${LOADED}`}</p>}
      {ofLinks > 0 && <p className="dlg-hint">The shaping of its links is set on each link.</p>}
    </details>
  );
};

export default Configuration;
