// Outcome of a configure call. The endpoint answers 200 even when an action
// failed, so the statuses inside are what count; a 400 carries its own error.
export const configureOutcome = async (res) => {
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new Error(data?.error || `HTTP ${res.status}`);
  const results = data?.action_results || [];
  if (results.length === 0) throw new Error('the backend returned no result');
  const failed = results.filter((r) => r.status === 'failed');
  if (failed.length > 0) {
    throw new Error(
      failed.map((r) => `${r.resolved_pod || r.pod}: ${r.error || 'rejected'}`).join('; ')
    );
  }
  // What the daemon refused of a declared shaping comes apart from the actions.
  const refused = (data?.errors || []).map((e) => e.error).filter(Boolean);
  if (refused.length > 0) throw new Error(refused.join('; '));
  return { ...results[0], warnings: data?.warnings || [] };
};
