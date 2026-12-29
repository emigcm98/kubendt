import React, { createContext, useCallback, useContext, useEffect, useId, useState } from 'react';
import { ReactComponent as SuccessIcon } from '../../assets/images/icons/success.svg';

// How a field stands with the draft: nothing to apply, written and applied on
// Enter, or one that cannot be as it is.
export const TO_APPLY = 'to-apply';
export const HELD = 'held';

const Tell = createContext(null);

// Tells the panel a field is in how it stands.
export const useStanding = (standing) => {
  const tell = useContext(Tell);
  const id = useId();
  useEffect(() => {
    tell?.(id, standing);
    return () => tell?.(id, '');
  }, [tell, id, standing]);
};

const Standing = ({ now }) =>
  now ? (
    <span
      className="editor-standing editor-standing-pending"
      role="status"
      title="Leaving the field applies it too. Esc undoes it."
    >
      <span className="editor-standing-dot" aria-hidden="true" />
      {now === TO_APPLY ? 'Not applied, press Enter' : 'Not applied yet'}
    </span>
  ) : (
    <span className="editor-standing" role="status">
      <SuccessIcon className="app-icon" aria-hidden="true" />
      Applied
    </span>
  );

// The settings of one thing picked: its icon and name, whether all that is
// written in the panel is applied, and what can be done with it.
const SidePanel = ({ icon, title, actions, children }) => {
  const [standings, setStandings] = useState({});
  const tell = useCallback(
    (id, standing) =>
      setStandings((was) =>
        (was[id] || '') === (standing || '') ? was : { ...was, [id]: standing }
      ),
    []
  );
  const all = Object.values(standings);
  return (
    <>
      <div className="editor-side-head">
        {icon}
        <div className="editor-side-title">
          <h2>{title}</h2>
          <Standing now={[TO_APPLY, HELD].find((s) => all.includes(s))} />
        </div>
        {actions}
      </div>
      <Tell.Provider value={tell}>{children}</Tell.Provider>
    </>
  );
};

export default SidePanel;
