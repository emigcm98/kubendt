import React, { useEffect, useId, useRef, useState } from 'react';
import { HELD, TO_APPLY, useStanding } from './SidePanel';
import { ReactComponent as CloseIcon } from '../../assets/images/icons/close.svg';
import { ReactComponent as PlusIcon } from '../../assets/images/icons/plus.svg';

// One text of a node, written to the draft when the field is left or on Enter,
// so a word is one step of the undo. problemOf says why a text cannot be taken,
// and one that cannot stays in the field only. An onCommit that answers false
// did not take it, or not yet, and the field goes back to what the draft has.
export const TextField = ({
  label,
  value,
  onCommit,
  problemOf = () => '',
  placeholder,
  hint,
  list,
  title,
}) => {
  const id = useId();
  const [text, setText] = useState(value);
  useEffect(() => setText(value), [value]);
  const problem = text === value ? '' : problemOf(text.trim());
  useStanding(problem ? HELD : text.trim() === value ? '' : TO_APPLY);
  const commit = () => {
    if (text.trim() === value || problem) return;
    if (onCommit(text.trim()) === false) setText(value);
  };
  return (
    <div>
      <label className="dlg-label" htmlFor={id}>
        {label}
      </label>
      <input
        id={id}
        className="dlg-input"
        value={text}
        placeholder={placeholder}
        title={title}
        list={list}
        spellCheck={false}
        autoComplete="off"
        aria-invalid={problem ? 'true' : undefined}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            // Or the same press would answer a question the change asks.
            e.preventDefault();
            commit();
          }
          if (e.key === 'Escape') setText(value);
        }}
      />
      {problem && <p className="dlg-hint link-form-problem">{problem}</p>}
      {hint && !problem && <p className="dlg-hint">{hint}</p>}
    </div>
  );
};

export const SelectField = ({ label, value, onCommit, children, hint, title, disabled }) => {
  const id = useId();
  return (
    <div>
      <label className="dlg-label" htmlFor={id}>
        {label}
      </label>
      <select
        id={id}
        className="dlg-input"
        value={value}
        title={title}
        disabled={disabled}
        onChange={(e) => onCommit(e.target.value)}
      >
        {children}
      </select>
      {hint && <p className="dlg-hint">{hint}</p>}
    </div>
  );
};

// A list of a node, a row for each entry: its variables, files, devices or
// ports. An entry is written once whole says it is, and until then it is only
// in the panel. children draws a row from its entry and a setter, which writes
// at once when told to.
export const RowsField = ({ label, rows, blank, whole, onCommit, add, children }) => {
  const [local, setLocal] = useState(rows);
  // The rows as they are now, for a setter that comes late, as an upload's.
  const ref = useRef(rows);
  const show = (next) => {
    ref.current = next;
    setLocal(next);
  };
  const sent = JSON.stringify(rows);
  useEffect(() => {
    // What the draft has now, unless it is what these rows wrote.
    if (JSON.stringify(ref.current.filter(whole)) !== sent) show(JSON.parse(sent));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sent]);
  const commit = () => {
    const entries = ref.current.filter(whole);
    if (JSON.stringify(entries) !== sent) onCommit(entries);
  };
  const put = (next, now) => {
    show(next);
    if (now) commit();
  };
  const half = local.some((r) => !whole(r) && JSON.stringify(r) !== JSON.stringify(blank));
  useStanding(JSON.stringify(local.filter(whole)) !== sent ? TO_APPLY : half ? HELD : '');
  return (
    <div className="editor-rows">
      <span className="dlg-label">{label}</span>
      {local.map((row, i) => (
        <div
          className="editor-row"
          key={i}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.target.tagName !== 'INPUT') return;
            if (e.key === 'Enter') {
              e.preventDefault();
              commit();
            }
            if (e.key === 'Escape') show(rows);
          }}
        >
          {children(
            row,
            (patch, now) =>
              put(
                ref.current.map((r, j) => (j === i ? { ...r, ...patch } : r)),
                now
              ),
            i
          )}
          <button
            type="button"
            className="editor-icon-btn"
            title="Remove"
            onClick={() =>
              put(
                ref.current.filter((_, j) => j !== i),
                true
              )
            }
          >
            <CloseIcon className="app-icon" aria-hidden="true" />
          </button>
        </div>
      ))}
      {half && <p className="dlg-hint">Not applied until it is whole.</p>}
      <button
        type="button"
        className="editor-add"
        onClick={() => put([...ref.current, blank], false)}
      >
        <PlusIcon className="app-icon" aria-hidden="true" />
        {add}
      </button>
    </div>
  );
};
