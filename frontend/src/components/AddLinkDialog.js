import React, { useEffect, useMemo, useState } from 'react';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import { ReactComponent as LinkIcon } from '../assets/images/icons/link.svg';
import {
  SHAPING_FIELDS,
  addressList,
  addressProblem,
  ifaceProblem,
  linkSpec,
  nextInterface,
  pairCheck,
  shapingProblems,
} from './addLink';
import { NO_KIND_TEXT, kindText } from './linkKinds';
import './Dialog.css';
import './AddLinkDialog.css';

// The two nodes picked on the graph joined by a new link: an interface and
// optional addresses on each end, the link's kind and name, and folded away
// its own shaping and MTU. A node that wires its links only when it starts
// is said to be recreated by it.
const AddLinkDialog = ({ ends, kinds, onCancel, onSubmit }) => {
  const [form, setForm] = useState(() =>
    ends.map((e) => ({ iface: nextInterface(e.used, e.naming), address: '' }))
  );
  const [kind, setKind] = useState('');
  const [name, setName] = useState('');
  const [shaping, setShaping] = useState({});

  useEffect(() => {
    const onKey = (e) => {
      if (e.key === 'Escape') onCancel();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onCancel]);

  const ifaceProblems = form.map((f, i) => ifaceProblem(f.iface, ends[i].used, ends[i].naming));
  // Both ends on one pod cannot take the same interface.
  if (ends[0].pod === ends[1].pod && form[0].iface && form[0].iface === form[1].iface) {
    ifaceProblems[1] = 'Both ends are on this node: give them different interfaces.';
  }
  const addrProblems = form.map((f) => addressProblem(f.address));
  const pair = pairCheck(form[0].address, form[1].address);
  const nameProblem =
    name.length > 16 || /["/\\]/.test(name) ? 'Up to 16 characters, no quotes or slashes.' : '';
  const shapeProblems = shapingProblems(shaping, [
    ...addressList(form[0].address),
    ...addressList(form[1].address),
  ]);
  const shapingSet = SHAPING_FIELDS.filter(([f]) => (shaping[f] || '').trim()).map(([f]) =>
    f === 'mtu' ? `MTU ${shaping[f].trim()}` : shaping[f].trim()
  );
  const recreated = useMemo(() => ends.filter((e) => e.liveLinks === false), [ends]);
  const ok =
    [...ifaceProblems, ...addrProblems].every((p) => !p) &&
    !pair.problem &&
    !nameProblem &&
    Object.keys(shapeProblems).length === 0;

  const set = (i, field) => (e) => {
    const value = field === 'iface' ? e.target.value.trim() : e.target.value;
    setForm((prev) => prev.map((f, j) => (j === i ? { ...f, [field]: value } : f)));
  };

  const submit = (e) => {
    e.preventDefault();
    if (!ok) return;
    onSubmit(
      linkSpec(
        { pod: ends[0].pod, ...form[0] },
        { pod: ends[1].pod, ...form[1] },
        { kind, name: name.trim(), shaping }
      )
    );
  };

  return (
    <div className="dlg-overlay" onClick={onCancel}>
      <form
        className="dlg dlg-mid add-link"
        role="dialog"
        aria-label="Add a link"
        onClick={(e) => e.stopPropagation()}
        onSubmit={submit}
      >
        <div className="dlg-head">
          <LinkIcon className="app-icon" aria-hidden="true" />
          <h2 className="dlg-title">Add a link</h2>
          <button type="button" className="dlg-close" onClick={onCancel} title="Close">
            <CloseIcon className="app-icon" />
          </button>
        </div>
        <div className="dlg-body">
          <div className="add-link-ends">
            {ends.map((end, i) => (
              <fieldset className="add-link-end" key={end.pod + i}>
                <legend className="add-link-node">
                  {end.icon && <img src={end.icon} alt="" />}
                  <span title={end.pod}>{end.label}</span>
                </legend>
                <label className="dlg-label" htmlFor={`add-link-iface-${i}`}>
                  Interface
                </label>
                <input
                  id={`add-link-iface-${i}`}
                  className="dlg-input"
                  value={form[i].iface}
                  onChange={set(i, 'iface')}
                  aria-invalid={ifaceProblems[i] ? 'true' : undefined}
                  autoFocus={i === 0}
                />
                {ifaceProblems[i] && (
                  <p className="dlg-hint add-link-problem">{ifaceProblems[i]}</p>
                )}
                <label className="dlg-label" htmlFor={`add-link-addr-${i}`}>
                  Addresses
                </label>
                <input
                  id={`add-link-addr-${i}`}
                  className="dlg-input"
                  value={form[i].address}
                  onChange={set(i, 'address')}
                  placeholder="optional, as 10.0.0.1/30, fd00::1/64"
                  title="One address or several, split by commas. The first is wired with the link, the rest are set right after."
                  aria-invalid={addrProblems[i] ? 'true' : undefined}
                />
                {addrProblems[i] && <p className="dlg-hint add-link-problem">{addrProblems[i]}</p>}
              </fieldset>
            ))}
          </div>
          <div className="add-link-row">
            {kinds && (
              <div>
                <label className="dlg-label" htmlFor="add-link-kind">
                  Kind
                </label>
                <select
                  id="add-link-kind"
                  className="dlg-input"
                  value={kind}
                  onChange={(e) => setKind(e.target.value)}
                >
                  <option value="">{NO_KIND_TEXT}</option>
                  {kinds.map((k) => (
                    <option key={k.name} value={k.name}>
                      {kindText(kinds, k.name)}
                    </option>
                  ))}
                </select>
              </div>
            )}
            <div>
              <label className="dlg-label" htmlFor="add-link-name">
                Name
              </label>
              <input
                id="add-link-name"
                className="dlg-input"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="optional, as WAN"
                aria-invalid={nameProblem ? 'true' : undefined}
              />
              {nameProblem && <p className="dlg-hint add-link-problem">{nameProblem}</p>}
            </div>
          </div>
          <details className="add-link-shaping">
            <summary>
              Shaping and MTU
              {shapingSet.length > 0 && (
                <span className="add-link-shaping-set"> · {shapingSet.join(', ')}</span>
              )}
            </summary>
            <p className="dlg-hint">
              The same on both ends, so each direction gets it: a delay of 10ms is 20ms there and
              back.
            </p>
            <div className="add-link-shaping-fields">
              {SHAPING_FIELDS.map(([field, label, example]) => (
                <div key={field}>
                  <label className="dlg-label" htmlFor={`add-link-${field}`}>
                    {label}
                  </label>
                  <input
                    id={`add-link-${field}`}
                    className="dlg-input"
                    value={shaping[field] || ''}
                    onChange={(e) => setShaping((prev) => ({ ...prev, [field]: e.target.value }))}
                    placeholder={example}
                    aria-invalid={shapeProblems[field] ? 'true' : undefined}
                  />
                </div>
              ))}
            </div>
            {SHAPING_FIELDS.filter(([f]) => shapeProblems[f]).map(([f, label]) => (
              <p className="dlg-hint add-link-problem" key={f}>
                {label}: {shapeProblems[f]}
              </p>
            ))}
          </details>
          {pair.problem && <p className="dlg-hint add-link-problem">{pair.problem}</p>}
          {pair.apart && <p className="dlg-hint">The two ends share no subnet.</p>}
          {recreated.map((e) => (
            <p className="dlg-hint add-link-recreate" key={e.pod}>
              {e.label} wires its links only when it starts: adding this one recreates it, and its
              configuration is put back.
            </p>
          ))}
        </div>
        <div className="dlg-foot">
          <button type="button" className="dlg-btn dlg-btn-quiet" onClick={onCancel}>
            Cancel
          </button>
          <button type="submit" className="dlg-btn dlg-btn-primary" disabled={!ok}>
            Add link
          </button>
        </div>
      </form>
    </div>
  );
};

export default AddLinkDialog;
