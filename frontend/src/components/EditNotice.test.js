import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import EditNotice from './EditNotice';
import { useEditLock } from './useEditLock';
import { AuthContext } from '../auth/AuthContext';

const Page = () => {
  const [edit, readEdit] = useEditLock('lab');
  return <EditNotice namespace="lab" edit={edit} onEnded={readEdit} />;
};

const show = (identity = 'bob') =>
  render(
    <AuthContext.Provider value={{ identity }}>
      <Page />
    </AuthContext.Provider>
  );

// The backend's word on who edits, changed as a test goes. null is an error.
const backend = (first) => {
  const state = { lock: first, ended: 0, refuse: '' };
  jest.spyOn(global, 'fetch').mockImplementation(async (url, opts) => {
    if (opts?.method === 'DELETE') {
      if (state.refuse)
        return { ok: false, status: 403, json: async () => ({ error: state.refuse }) };
      state.ended += 1;
      state.lock = undefined;
      return { ok: true, status: 200, json: async () => ({ ended: true }) };
    }
    if (state.lock === null) return { ok: false, status: 502, json: async () => ({}) };
    return {
      ok: true,
      status: 200,
      json: async () => ({ operation_lock: null, edit_lock: state.lock || null }),
    };
  });
  return state;
};

const edit = (more) => ({
  by: 'ana',
  started_at: new Date().toISOString(),
  may_end: false,
  ...more,
});

describe('the notice of an edit', () => {
  afterEach(() => {
    jest.restoreAllMocks();
    jest.useRealTimers();
  });

  test('says nothing while nobody edits', async () => {
    backend(undefined);
    show();
    await waitFor(() => expect(global.fetch).toHaveBeenCalled());
    expect(screen.queryByRole('status')).toBeNull();
  });

  test('names who edits, with no way to end it for who may not', async () => {
    backend(edit());
    show();
    expect(await screen.findByText('ana')).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(/is editing this lab since/);
    expect(screen.queryByText('End the edit')).toBeNull();
  });

  test('knows the account of the other window and an edit with no account', async () => {
    const state = backend(edit({ by: 'bob' }));
    const { unmount } = show('bob');
    expect(await screen.findByText(/You are editing this lab in another window/)).toBeVisible();
    unmount();
    state.lock = edit({ by: '' });
    show('');
    expect(await screen.findByText('Someone')).toBeInTheDocument();
  });

  test('ends the edit once asked, and goes with it', async () => {
    const state = backend(edit({ may_end: true }));
    show();
    fireEvent.click(await screen.findByText('End the edit'));
    expect(state.ended).toBe(0);
    fireEvent.click(document.querySelector('.dlg-foot .dlg-btn:last-child'));
    await waitFor(() => expect(screen.queryByRole('status')).toBeNull());
    expect(state.ended).toBe(1);
  });

  test('says why an edit was not ended', async () => {
    const state = backend(edit({ may_end: true }));
    state.refuse = 'Not allowed for this account.';
    show();
    fireEvent.click(await screen.findByText('End the edit'));
    fireEvent.click(document.querySelector('.dlg-foot .dlg-btn:last-child'));
    expect(await screen.findByText(/Not allowed for this account/)).toBeInTheDocument();
  });

  test('follows the poll, and keeps what it knew when the backend does not answer', async () => {
    jest.useFakeTimers();
    const state = backend(undefined);
    show();
    await act(async () => {});
    expect(screen.queryByRole('status')).toBeNull();
    state.lock = edit();
    await act(async () => jest.advanceTimersByTime(15000));
    expect(screen.getByText('ana')).toBeInTheDocument();
    state.lock = null;
    await act(async () => jest.advanceTimersByTime(15000));
    expect(screen.getByText('ana')).toBeInTheDocument();
    state.lock = undefined;
    await act(async () => jest.advanceTimersByTime(15000));
    expect(screen.queryByRole('status')).toBeNull();
  });
});
