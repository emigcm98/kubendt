// The end of the logs a failed deploy answers with (`pod_logs`), as text for
// the error box: the pods are gone by then, this is all there is to read.
export const podLogTailsText = (tails) =>
  (tails || [])
    .map((t) => {
      const runs = [t.previous_log, t.log].filter(Boolean);
      const restarted =
        t.restarts > 0 ? `, restarted ${t.restarts} time${t.restarts === 1 ? '' : 's'}` : '';
      return `${t.pod}${restarted}, the end of its log:\n${runs.join('\n(restarted)\n')}`;
    })
    .join('\n\n');
