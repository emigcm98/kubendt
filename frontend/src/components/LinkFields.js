import React from 'react';
import { SHAPING_FIELDS } from './linkForm';
import { NO_KIND_TEXT, kindText } from './linkKinds';
import './Dialog.css';
import './LinkFields.css';

// The fields of a link: an interface and optional addresses on each end, the
// link's kind and name, and folded away its own shaping and MTU. kinds is null
// where the cluster takes none.
const LinkFields = ({ ends, form, problems, onChange, kinds }) => {
  const setEnd = (i, field, value) =>
    onChange({ ...form, ends: form.ends.map((f, j) => (j === i ? { ...f, [field]: value } : f)) });
  const set = (field, value) => onChange({ ...form, [field]: value });
  const { shaping } = form;
  const shapingSet = SHAPING_FIELDS.filter(([f]) => (shaping[f] || '').trim()).map(([f]) =>
    f === 'mtu' ? `MTU ${shaping[f].trim()}` : shaping[f].trim()
  );

  return (
    <>
      <div className="link-form-ends">
        {ends.map((end, i) => (
          <fieldset className="link-form-end" key={end.pod + i}>
            <legend className="link-form-node">
              {end.icon && <img src={end.icon} alt="" />}
              <span title={end.pod}>{end.label}</span>
            </legend>
            {end.external ? (
              <p className="dlg-hint">{end.external}</p>
            ) : (
              <>
                <label className="dlg-label" htmlFor={`link-form-iface-${i}`}>
                  Interface
                </label>
                <input
                  id={`link-form-iface-${i}`}
                  className="dlg-input"
                  value={form.ends[i].iface}
                  onChange={(e) => setEnd(i, 'iface', e.target.value.trim())}
                  aria-invalid={problems.ifaces[i] ? 'true' : undefined}
                />
                {problems.ifaces[i] && (
                  <p className="dlg-hint link-form-problem">{problems.ifaces[i]}</p>
                )}
                <label className="dlg-label" htmlFor={`link-form-addr-${i}`}>
                  Addresses
                </label>
                <input
                  id={`link-form-addr-${i}`}
                  className="dlg-input"
                  value={form.ends[i].address}
                  onChange={(e) => setEnd(i, 'address', e.target.value)}
                  placeholder="optional, as 10.0.0.1/30, fd00::1/64"
                  title="One address or several, split by commas. The first is wired with the link, the rest are set right after."
                  aria-invalid={problems.addresses[i] ? 'true' : undefined}
                />
                {problems.addresses[i] && (
                  <p className="dlg-hint link-form-problem">{problems.addresses[i]}</p>
                )}
              </>
            )}
          </fieldset>
        ))}
      </div>
      <div className="link-form-row">
        {kinds && (
          <div>
            <label className="dlg-label" htmlFor="link-form-kind">
              Kind
            </label>
            <select
              id="link-form-kind"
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
          <label className="dlg-label" htmlFor="link-form-name">
            Name
          </label>
          <input
            id="link-form-name"
            className="dlg-input"
            value={form.name}
            onChange={(e) => set('name', e.target.value)}
            placeholder="optional, as WAN"
            aria-invalid={problems.name ? 'true' : undefined}
          />
          {problems.name && <p className="dlg-hint link-form-problem">{problems.name}</p>}
        </div>
      </div>
      <details className="link-form-shaping">
        <summary>
          Shaping and MTU
          {shapingSet.length > 0 && (
            <span className="link-form-shaping-set"> · {shapingSet.join(', ')}</span>
          )}
        </summary>
        <p className="dlg-hint">
          The same on both ends, so each direction gets it: a delay of 10ms is 20ms there and back.
        </p>
        <div className="link-form-shaping-fields">
          {SHAPING_FIELDS.map(([field, label, example]) => (
            <div key={field}>
              <label className="dlg-label" htmlFor={`link-form-${field}`}>
                {label}
              </label>
              <input
                id={`link-form-${field}`}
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
          <p className="dlg-hint link-form-problem" key={f}>
            {label}: {problems.shaping[f]}
          </p>
        ))}
      </details>
      {problems.pair.problem && (
        <p className="dlg-hint link-form-problem">{problems.pair.problem}</p>
      )}
      {problems.pair.apart && <p className="dlg-hint">The two ends share no subnet.</p>}
    </>
  );
};

export default LinkFields;
