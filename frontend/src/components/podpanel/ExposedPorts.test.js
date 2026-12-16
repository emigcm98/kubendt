import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import ExposedPorts, { exposedAddress, exposedLink } from './ExposedPorts';

const pod = { name: 'office-0' };
const open = { port: 80, protocol: 'tcp', nodePort: 31742, host: '10.0.0.21' };
const listing = (exposed, exposePorts) => ({
  ok: true,
  json: () =>
    Promise.resolve({ exposePorts, pods: [{ name: 'office-0', exposed }, { name: 'web-0' }] }),
});

test('a TCP port is a link, by https on the ports that speak it, and a UDP one is not', () => {
  expect(exposedLink(open)).toBe('http://10.0.0.21:31742');
  expect(exposedLink({ ...open, port: 443 })).toBe('https://10.0.0.21:31742');
  expect(exposedLink({ ...open, protocol: 'udp' })).toBeNull();
  expect(exposedAddress({ ...open, protocol: 'udp' })).toBe('10.0.0.21:31742');
});

test('nothing is drawn for an account that may not open ports on a pod with none', async () => {
  global.fetch = jest.fn(() => Promise.resolve(listing(undefined, false)));
  const { container } = render(<ExposedPorts namespace="lab" pod={pod} />);
  await waitFor(() =>
    expect(global.fetch).toHaveBeenCalledWith(expect.stringContaining('/pods/lab'))
  );
  expect(container).toBeEmptyDOMElement();
});

test('an open port is shown to an account that may not open or close one', async () => {
  global.fetch = jest.fn(() => Promise.resolve(listing([open], false)));
  render(<ExposedPorts namespace="lab" pod={pod} />);
  const link = await screen.findByRole('link', { name: '10.0.0.21:31742' });
  expect(link).toHaveAttribute('href', 'http://10.0.0.21:31742');
  expect(screen.queryByRole('button')).not.toBeInTheDocument();
});

test('a port is opened with its protocol and the row reads the listing again', async () => {
  let exposed = [];
  global.fetch = jest.fn((url, options) => {
    if (options?.method === 'POST') {
      exposed = [open];
      return Promise.resolve({ ok: true, json: () => Promise.resolve(open) });
    }
    return Promise.resolve(listing(exposed, true));
  });
  render(<ExposedPorts namespace="lab" pod={pod} />);
  const button = await screen.findByRole('button', { name: 'Expose' });
  expect(button).toBeDisabled();
  fireEvent.change(screen.getByLabelText('Port to expose'), { target: { value: '80' } });
  fireEvent.click(button);
  await screen.findByRole('link', { name: '10.0.0.21:31742' });
  const post = global.fetch.mock.calls.find(([, o]) => o?.method === 'POST');
  expect(post[0]).toContain('/pods/expose/lab/office-0');
  expect(JSON.parse(post[1].body)).toEqual({ port: 80, protocol: 'tcp' });
});

test('a refusal is read under the form, and a port closes by its protocol', async () => {
  global.fetch = jest.fn((url, options) => {
    if (options?.method === 'POST') {
      return Promise.resolve({
        ok: false,
        status: 403,
        json: () => Promise.resolve({ error: 'over the quota' }),
      });
    }
    if (options?.method === 'DELETE')
      return Promise.resolve({ ok: true, json: () => Promise.resolve({}) });
    return Promise.resolve(listing([open], true));
  });
  render(<ExposedPorts namespace="lab" pod={pod} />);
  fireEvent.change(await screen.findByLabelText('Port to expose'), { target: { value: '8080' } });
  fireEvent.click(screen.getByRole('button', { name: 'Expose' }));
  expect(await screen.findByText('over the quota')).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'close' }));
  await waitFor(() =>
    expect(global.fetch).toHaveBeenCalledWith(
      expect.stringContaining('/pods/expose/lab/office-0/80?protocol=tcp'),
      expect.objectContaining({ method: 'DELETE' })
    )
  );
});
