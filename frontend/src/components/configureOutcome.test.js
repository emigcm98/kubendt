import { configureOutcome } from './configureOutcome';

const answer = (status, body) => ({
  ok: status >= 200 && status < 300,
  status,
  json: async () => body,
});

describe('configureOutcome', () => {
  it('returns the action that ran, with the warnings', async () => {
    const out = await configureOutcome(
      answer(200, {
        action_results: [{ pod: 'r-0', status: 'success' }],
        warnings: [{ kind: 'x' }],
      })
    );
    expect(out.status).toBe('success');
    expect(out.warnings).toEqual([{ kind: 'x' }]);
  });

  it('reads a failed action out of a 200', async () => {
    await expect(
      configureOutcome(
        answer(200, {
          action_results: [
            { pod: 'h', resolved_pod: 'h-0', status: 'failed', error: 'exec timeout after 30s' },
          ],
        })
      )
    ).rejects.toThrow('h-0: exec timeout after 30s');
  });

  it('carries the error of a refused request', async () => {
    await expect(
      configureOutcome(answer(409, { error: 'the pod is being recovered' }))
    ).rejects.toThrow('the pod is being recovered');
    await expect(configureOutcome(answer(502, null))).rejects.toThrow('HTTP 502');
  });

  it('does not take an answer with no result for a success', async () => {
    await expect(configureOutcome(answer(200, {}))).rejects.toThrow('no result');
  });
});
