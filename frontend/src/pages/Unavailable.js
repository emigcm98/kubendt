import React, { useEffect, useRef, useState } from 'react';
import { Shell } from './Login';

const TEXTS = {
  down: {
    title: 'KubeNDT is not answering',
    lead: 'This page could not reach the KubeNDT backend. It may be starting, or stopped.',
  },
  waiting: {
    title: 'The cluster is not answering',
    lead: 'KubeNDT is running, but the API of its Kubernetes cluster does not answer. The accounts live in the cluster, so nobody can sign in until it does.',
  },
};

const RETRY_EVERY = 5000;
// A try that fails at once would look like a button that does nothing.
const SHOWN_FOR = 700;

const clock = () => new Date().toLocaleTimeString();

// Shown in place of the login when there is nothing to sign in against: the
// backend does not answer, or it waits for its cluster. It asks again by
// itself and goes on as soon as there is an answer.
export default function Unavailable({ what, onRetry }) {
  const [busy, setBusy] = useState(false);
  const [triedAt, setTriedAt] = useState('');
  const here = useRef(true);

  useEffect(() => {
    here.current = true;
    const id = setInterval(onRetry, RETRY_EVERY);
    return () => {
      here.current = false;
      clearInterval(id);
    };
  }, [onRetry]);

  // An answer takes this page away, so being here after a try means it failed.
  const tryNow = async () => {
    setBusy(true);
    await Promise.all([onRetry(), new Promise((done) => setTimeout(done, SHOWN_FOR))]);
    if (!here.current) return;
    setBusy(false);
    setTriedAt(clock());
  };

  const { title, lead } = TEXTS[what] || TEXTS.down;
  return (
    <Shell title={title} lead={lead}>
      <p className="login-note" role="status">
        {triedAt ? `Still no answer at ${triedAt}. ` : ''}
        Trying again every few seconds, nothing to reload.
      </p>
      <button type="button" className="login-btn" onClick={tryNow} disabled={busy}>
        {busy ? 'Trying…' : 'Try now'}
      </button>
    </Shell>
  );
}
