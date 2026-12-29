import React, { useEffect, useMemo, useState } from 'react';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import { ReactComponent as LinkIcon } from '../assets/images/icons/link.svg';
import LinkFields from './LinkFields';
import { linkForm, linkProblems, linkSpec, nextInterface } from './addLink';
import './Dialog.css';
import './AddLinkDialog.css';

// The two nodes picked on the graph joined by a new link. A node that wires its
// links only when it starts is said to be recreated by it.
const AddLinkDialog = ({ ends, kinds, onCancel, onSubmit }) => {
  const [form, setForm] = useState(() =>
    linkForm(...ends.map((e) => nextInterface(e.used, e.naming)))
  );

  useEffect(() => {
    const onKey = (e) => {
      if (e.key === 'Escape') onCancel();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onCancel]);

  const problems = linkProblems(form, ends);
  const recreated = useMemo(() => ends.filter((e) => e.liveLinks === false), [ends]);

  const submit = (e) => {
    e.preventDefault();
    if (problems.any) return;
    onSubmit(
      linkSpec(
        { pod: ends[0].pod, ...form.ends[0] },
        { pod: ends[1].pod, ...form.ends[1] },
        { ...form, name: form.name.trim() }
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
          <LinkFields
            ends={ends}
            form={form}
            problems={problems}
            onChange={setForm}
            kinds={kinds}
            focus
          />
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
          <button type="submit" className="dlg-btn dlg-btn-primary" disabled={problems.any}>
            Add link
          </button>
        </div>
      </form>
    </div>
  );
};

export default AddLinkDialog;
