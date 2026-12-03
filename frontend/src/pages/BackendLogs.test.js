import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import BackendLogs from './BackendLogs';

const line = (seq, level, message) => ({
  seq,
  level,
  message,
  time: `2026-12-03T20:26:${String(seq % 60).padStart(2, '0')}+01:00`,
});
const snapshot = (instance, entries, extra = {}) => ({
  instance,
  started: '2026-12-03T20:26:00+01:00',
  level: 'info',
  capacity: 5000,
  first: entries.length ? entries[0].seq : 0,
  last: entries.length ? entries[entries.length - 1].seq : 0,
  entries,
  ...extra,
});

// The answers to the reads of the log, in order, the last one repeated.
const serve = (answers) => {
  const asked = [];
  const queue = [...answers];
  global.fetch = jest.fn((url, opts) => {
    asked.push(`${opts?.method || 'GET'} ${url.replace(/^.*?(\/(backend|settings))/, '$1')}`);
    if (opts?.method === 'PUT') {
      return Promise.resolve({ ok: true, json: () => Promise.resolve({ settings: [] }) });
    }
    const next = queue.length > 1 ? queue.shift() : queue[0];
    return Promise.resolve({ ok: true, json: () => Promise.resolve(next) });
  });
  return asked;
};

const first = [
  line(1, 'info', 'KubeNDT backend listening on :8080'),
  line(2, 'warn', 'Could not read the settings, keeping the last reading: timeout'),
  line(3, 'error', 'Recovery: gave up on lab/r1-0 after 3 tries'),
];

beforeEach(() => jest.useFakeTimers());
afterEach(() => jest.useRealTimers());
const tick = () => act(async () => jest.advanceTimersByTime(2000));

test('the log is shown with its levels, filtered by level and searched', async () => {
  serve([snapshot('a', first)]);
  render(<BackendLogs canSetLevel={false} />);
  expect(await screen.findByText('KubeNDT backend listening on :8080')).toBeInTheDocument();
  expect(screen.getByText('3 lines')).toBeInTheDocument();
  expect(screen.getByText(/since 2026-12-03/)).toBeInTheDocument();
  // An admin that is not the owner reads the level, with nothing to change it.
  expect(screen.getByText('info', { selector: 'strong' })).toBeInTheDocument();

  fireEvent.change(screen.getByLabelText('Levels shown'), { target: { value: 'warn' } });
  expect(screen.queryByText('KubeNDT backend listening on :8080')).not.toBeInTheDocument();
  expect(screen.getByText('2 of 3')).toBeInTheDocument();

  fireEvent.change(screen.getByPlaceholderText(/Search the lines/), {
    target: { value: 'LAB/R1' },
  });
  expect(screen.getByText('1 of 3')).toBeInTheDocument();
  expect(screen.getByText('lab/r1', { selector: 'mark' })).toBeInTheDocument();
});

test('a follow asks for what came after its last line', async () => {
  const asked = serve([
    snapshot('a', first),
    snapshot('a', [line(4, 'info', 'admin (owner) POST /network/configure/lab')]),
    snapshot('a', [], { first: 1, last: 4 }),
  ]);
  render(<BackendLogs canSetLevel={false} />);
  await screen.findByText('3 lines');
  await tick();
  expect(await screen.findByText('admin (owner) POST /network/configure/lab')).toBeInTheDocument();
  await tick();
  expect(asked.slice(0, 3)).toEqual([
    'GET /backend/logs?after=0',
    'GET /backend/logs?after=3',
    'GET /backend/logs?after=4',
  ]);
  expect(screen.getByText('4 lines')).toBeInTheDocument();
});

test('a read that is slow is not asked again before it answers', async () => {
  let answer;
  global.fetch = jest.fn(
    () =>
      new Promise((resolve) => {
        answer = () => resolve({ ok: true, json: () => Promise.resolve(snapshot('a', first)) });
      })
  );
  render(<BackendLogs canSetLevel={false} />);
  await tick();
  await tick();
  await tick();
  expect(global.fetch).toHaveBeenCalledTimes(1);
  await act(async () => answer());
  expect(await screen.findByText('3 lines')).toBeInTheDocument();
  expect(screen.getAllByText('KubeNDT backend listening on :8080')).toHaveLength(1);
  await tick();
  expect(global.fetch).toHaveBeenCalledTimes(2);
  expect(global.fetch.mock.calls[1][0]).toMatch(/after=3$/);
});

test('a backend that restarted is read from its first line, what was read stays', async () => {
  const asked = serve([
    snapshot('a', first),
    snapshot('b', []),
    snapshot('b', [line(1, 'info', 'KubeNDT backend listening on :8080 again')]),
    snapshot('b', [], { first: 1, last: 1 }),
  ]);
  render(<BackendLogs canSetLevel={false} />);
  await screen.findByText('3 lines');
  await tick();
  expect(await screen.findByText('the backend restarted')).toBeInTheDocument();
  expect(screen.getByText('KubeNDT backend listening on :8080 again')).toBeInTheDocument();
  expect(screen.getByText('Recovery: gave up on lab/r1-0 after 3 tries')).toBeInTheDocument();
  expect(asked.slice(1, 3)).toEqual(['GET /backend/logs?after=3', 'GET /backend/logs']);
  await tick();
  expect(asked[3]).toBe('GET /backend/logs?after=1');
});

test('lines the memory dropped between two reads are said', async () => {
  serve([
    snapshot('a', first),
    snapshot('a', [line(5004, 'info', 'much later')], { first: 5, last: 5004 }),
    snapshot('a', [], { first: 5, last: 5004 }),
  ]);
  render(<BackendLogs canSetLevel={false} />);
  await screen.findByText('3 lines');
  await tick();
  expect(await screen.findByText('5000 line(s) not kept')).toBeInTheDocument();
});

test('the owner sets the level the backend logs from', async () => {
  const asked = serve([snapshot('a', first)]);
  render(<BackendLogs canSetLevel />);
  await screen.findByText('3 lines');
  const select = screen.getByLabelText(/Logging from/);
  expect(select).toHaveValue('info');
  fireEvent.change(select, { target: { value: 'debug' } });
  await waitFor(() => expect(asked).toContain('PUT /settings'));
  const put = global.fetch.mock.calls.find(([, opts]) => opts?.method === 'PUT');
  expect(JSON.parse(put[1].body)).toEqual({ values: { KUBENDT_LOG_LEVEL: 'debug' } });
  await waitFor(() => expect(select).toHaveValue('debug'));
});

test('a log that cannot be read says so', async () => {
  global.fetch = jest.fn(() => Promise.resolve({ ok: false, status: 403 }));
  render(<BackendLogs canSetLevel={false} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not read the log: HTTP 403');
});
