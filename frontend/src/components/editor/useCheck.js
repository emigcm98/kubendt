import { useEffect, useState } from 'react';
import { API_BASE_URL } from '../../config';

const WAIT_MS = 500;
const AGAIN_MS = 3000;

const NOTHING = { phase: 'empty', warnings: [], pods: [], told: false };
const wrong = (error) => ({ ...NOTHING, phase: 'wrong', error });

// What the backend says of the topology drawn, asked a moment after it stops
// changing. phase is empty, checking, same, ok or wrong, and on a lab that runs
// ok comes with the modify that takes it there and what that does to its pods,
// told while it checks what follows an ok. start is what the namespace has, read
// again it is asked again, and so it is by outside, whether the external network
// may be used. onBusy is called a while after an operation was found in course.
export const useCheck = (namespace, wanted, start, outside, onBusy) => {
  const [check, setCheck] = useState(NOTHING);
  const body = wanted?.nodes.length ? JSON.stringify(wanted) : '';
  const runs = !!start?.runs;

  useEffect(() => {
    if (!body) {
      setCheck(
        runs ? wrong('A lab needs a node. To take it all away, leave and clear it there.') : NOTHING
      );
      return undefined;
    }
    setCheck((was) => ({ ...was, phase: 'checking' }));
    const stop = new AbortController();
    let timer = setTimeout(async () => {
      try {
        const res = await fetch(`${API_BASE_URL}/network/diff-network/${namespace}`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body,
          signal: stop.signal,
        });
        const data = await res.json().catch(() => null);
        if (stop.signal.aborted) return;
        if (!res.ok) {
          setCheck(wrong(data?.error || `HTTP ${res.status}`));
          if (data?.current_operation) timer = setTimeout(onBusy, AGAIN_MS);
        } else if (!!data?.deploy === runs) {
          // Someone deployed or cleared it, before this edit or past it.
          setCheck(
            wrong(
              runs
                ? 'This namespace has no topology any more. Leave the editor to see it.'
                : 'This namespace has a topology now. Leave the editor to see it.'
            )
          );
        } else {
          setCheck({
            phase: data.same ? 'same' : 'ok',
            told: !data.same,
            warnings: data.warnings || [],
            pods: data.pods || [],
            modify: data.modify,
          });
        }
      } catch (err) {
        if (!stop.signal.aborted) setCheck(wrong(err.message));
      }
    }, WAIT_MS);
    return () => {
      clearTimeout(timer);
      stop.abort();
    };
  }, [namespace, body, start, runs, outside, onBusy]);

  return check;
};
