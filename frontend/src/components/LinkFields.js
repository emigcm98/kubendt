import React from 'react';
import { SHAPING_FIELDS } from './addLink';
import { NO_KIND_TEXT, kindText } from './linkKinds';
import './Dialog.css';
import './AddLinkDialog.css';

// The fields of a link, the same in the dialog that adds one to a lab and in
// the editor: an interface and optional addresses on each end, the link's kind
// and name, and folded away its own shaping and MTU. kinds is null where the
// cluster takes none.
const LinkFields = ({ ends, form, problems, onChange, kinds, focus = false }) => {
  const setEnd = (i, field, value) =>
    onChange({ ...form, ends: form.ends.map((f, j) => (j === i ? { ...f, [field]: value } : f)) });
  const set = (field, value) => onChange({ ...form, [field]: value });
  const { shaping } = form;
  const shapingSet = SHAPING_FIELDS.filter(([f]) => (shaping[f] || '').trim()).map(([f]) =>
    f === 'mtu' ? `MTU ${shaping[f].trim()}` : shaping[f].trim()
  );

  return (
    <>
      <div className="add-link-ends">
        {ends.map((end, i) => (
          <fieldset className="add-link-end" key={end.pod + i}>
            <legend className="add-link-node">
              {end.icon && <img src={end.icon} alt="" />}
              <span title={end.pod}>{end.label}</span>
            </legend>
            {end.external ? (
              <p className="dlg-hint">{end.external}</p>
            ) : (
              <>
                <label className="dlg-label" htmlFor={`add-link-iface-${i}`}>
                  Interface
                </label>
                <input
                  id={`add-link-iface-${i}`}
                  className="dlg-input"
                  value={form.ends[i].iface}
                  onChange={(e) => setEnd(i, 'iface', e.target.value.trim())}
                  aria-invalid={problems.ifaces[i] ? 'true' : undefined}
                  autoFocus={focus && i === 0}
                />
                {problems.ifaces[i] && (
                  <p className="dlg-hint add-link-problem">{problems.ifaces[i]}</p>
                )}
                <label className="dlg-label" htmlFor={`add-link-addr-${i}`}>
                  Addresses
                </label>
                <input
                  id={`add-link-addr-${i}`}
                  className="dlg-input"
                  value={form.ends[i].address}
                  onChange={(e) => setEnd(i, 'address', e.target.value)}
                  placeholder="optional, as 10.0.0.1/30, fd00::1/64"
                  title="One address or several, split by commas. The first is wired with the link, the rest are set right after."
                  aria-invalid={problems.addresses[i] ? 'true' : undefined}
                />
                {problems.addresses[i] && (
                  <p className="dlg-hint add-link-problem">{problems.addresses[i]}</p>
                )}
              </>
            )}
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
              value={form.kind}
              onChange={(e) => set('kind', e.target.value)}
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
            value={form.name}
            onChange={(e) => set('name', e.target.value)}
            placeholder="optional, as WAN"
            aria-invalid={problems.name ? 'true' : undefined}
          />
          {problems.name && <p className="dlg-hint add-link-problem">{problems.name}</p>}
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
          The same on both ends, so each direction gets it: a delay of 10ms is 20ms there and back.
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
                onChange={(e) => set('shaping', { ...shaping, [field]: e.target.value })}
                placeholder={example}
                aria-invalid={problems.shaping[field] ? 'true' : undefined}
              />
            </div>
          ))}
        </div>
        {SHAPING_FIELDS.filter(([f]) => problems.shaping[f]).map(([f, label]) => (
          <p className="dlg-hint add-link-problem" key={f}>
            {label}: {problems.shaping[f]}
          </p>
        ))}
      </details>
      {problems.pair.problem && (
        <p className="dlg-hint add-link-problem">{problems.pair.problem}</p>
      )}
      {problems.pair.apart && <p className="dlg-hint">The two ends share no subnet.</p>}
    </>
  );
};

export default LinkFields;
