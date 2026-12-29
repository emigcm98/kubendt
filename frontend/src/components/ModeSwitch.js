import React, { useEffect, useState } from 'react';
import './ModeSwitch.css';

const MODES = [
  ['operate', 'Operate'],
  ['edit', 'Edit'],
];

// The mode shown last. Each has a switch of its own, that slides from there.
let last = null;

// The two modes of a namespace, working on the lab as it runs or drawing it, in
// the same corner in both. title is about the other mode, held keeps it from
// being taken, and waiting marks that something drawn is not applied.
const ModeSwitch = ({ mode, title, held = false, waiting = false, onSwitch }) => {
  const [slides] = useState(() => !!last && last !== mode);
  useEffect(() => {
    last = mode;
  }, [mode]);
  return (
    <div
      className={`topbar-group mode-switch mode-switch-${mode}${slides ? ' mode-switch-slides' : ''}`}
      role="group"
      aria-label="Mode"
    >
      {MODES.map(([name, label]) => {
        const on = name === mode;
        return (
          <button
            key={name}
            type="button"
            className={`topbar-btn${on ? ' mode-switch-on' : ''}`}
            aria-pressed={on}
            disabled={!on && held}
            title={on ? undefined : title}
            onClick={on ? undefined : onSwitch}
          >
            {label}
            {name === 'edit' && waiting && (
              <span className="dirty-dot" aria-label="Changes not applied">
                •
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
};

export default ModeSwitch;
