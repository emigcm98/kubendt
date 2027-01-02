import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { LinkOffer } from './Cable';
import Configuration from './Configuration';
import LinkPanel from './LinkPanel';
import NodePanel from './NodePanel';
import { offersFor } from './ImagePicker';
import Palette from './Palette';
import { ApplyQuestion, CheckBox, DeployQuestion, Gaps, LabPanel } from './SidePanels';
import { fromTopology, startOf, toTopology, updateNode } from './draft';

const drivers = [
  { name: 'HostDriver', type: 'host', isDefault: true, knownImages: [] },
  { name: 'FRRRouterDriver', type: 'router', knownImages: ['quay.io/frrouting/frr:10.7.1'] },
  { name: 'VyOSRouterDriver', type: 'router', knownImages: ['localhost/vyos-router:dev'] },
];
const catalogue = {
  drivers,
  kinds: [{ name: 'serial', label: 'Serial', rate: '1544kbit', stroke: 'serial' }],
  kindsTaken: true,
  icons: null,
  images: [
    {
      image: 'reg.example/lab/vyos-router:dev',
      registry: 'campus',
      state: 'found',
      drivers: ['VyOSRouterDriver'],
      tried: [],
    },
    { image: 'reg.example/lab/x:1', registry: 'campus', state: 'found', drivers: [], tried: [] },
  ],
  files: ['a.conf'],
  readFiles: () => {},
};
const lab = (extra = {}) =>
  fromTopology(
    {
      nodes: [
        { name: 'r1', image: 'quay.io/frrouting/frr:10.7.1', driver: 'FRRRouterDriver', ...extra },
        { name: 'h1', image: 'alpine:3.24.2', driver: 'HostDriver' },
      ],
      links: [
        {
          node: 'r1',
          localIntf: 'eth1',
          peerNode: 'h1',
          peerIntf: 'eth1',
          delay: '5ms',
          name: 'a',
        },
        { node: 'r1', localIntf: 'eth2', peerNode: 'external', peerIntf: 'ens18' },
      ],
    },
    drivers
  );

const nodePanel = (draft, onUpdate) =>
  render(
    <NodePanel
      namespace="lab"
      draft={draft}
      node={draft.nodes[0]}
      catalogue={catalogue}
      onUpdate={onUpdate}
      onDuplicate={() => {}}
      onDelete={() => {}}
      headers={() => ({})}
    />
  );
const linkPanel = (draft, i, onUpdate) =>
  render(
    <LinkPanel
      draft={draft}
      link={draft.links[i]}
      catalogue={catalogue}
      onUpdate={onUpdate}
      onDelete={() => {}}
    />
  );

test('a text is written when its field is left, and one that cannot be is not', () => {
  const onUpdate = jest.fn();
  nodePanel(lab(), onUpdate);
  const name = screen.getByLabelText('Name');
  fireEvent.change(name, { target: { value: 'h1' } });
  fireEvent.blur(name);
  expect(screen.getByText('h1 is there already.')).toBeInTheDocument();
  expect(onUpdate).not.toHaveBeenCalled();
  fireEvent.change(name, { target: { value: 'edge' } });
  expect(onUpdate).not.toHaveBeenCalled();
  fireEvent.blur(name);
  expect(onUpdate).toHaveBeenCalledWith({ name: 'edge' });
});

// The image dialog of the first node, with what the backend finds of an image.
const pickImage = (draft, onUpdate, found = {}) => {
  global.fetch = jest.fn(async () => ({
    ok: true,
    json: async () => ({ state: 'found', host: 'docker.io', versions: [], drivers: [], ...found }),
  }));
  const view = nodePanel(draft, onUpdate);
  fireEvent.click(screen.getByRole('button', { name: /^Image/ }));
  return view;
};
const rows = () =>
  screen
    .getAllByRole('button', { pressed: false })
    .concat(screen.queryAllByRole('button', { pressed: true }))
    .map((b) => b.textContent)
    .sort();

test('a driver is offered its own images and the ones of nobody, never another driver’s', () => {
  const onUpdate = jest.fn();
  const { unmount } = pickImage(lab(), onUpdate);
  expect(rows()).toEqual([
    'quay.io/frrouting/frr:10.7.1Quay',
    'x:1No driver was tried with itcampus',
  ]);
  fireEvent.click(screen.getByRole('button', { name: /^x:1/ }));
  expect(onUpdate).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Use it' }));
  expect(onUpdate).toHaveBeenLastCalledWith({ image: 'reg.example/lab/x:1' });
  expect(screen.queryByRole('dialog')).toBeNull();
  unmount();
  pickImage(lab({ driver: 'VyOSRouterDriver', image: 'localhost/vyos-router:dev' }), onUpdate);
  expect(rows()).toEqual([
    'localhost/vyos-router:devOn the workers',
    'vyos-router:devcampus',
    'x:1No driver was tried with itcampus',
  ]);
});

test('an image of another driver may bring it, or not', () => {
  const onUpdate = jest.fn();
  const { unmount } = pickImage(lab(), onUpdate);
  const image = 'reg.example/lab/vyos-router:dev';
  fireEvent.change(screen.getByLabelText('Image'), { target: { value: image } });
  fireEvent.click(screen.getByRole('button', { name: 'Use it with VyOSRouterDriver' }));
  expect(onUpdate).toHaveBeenLastCalledWith({ image, driver: 'VyOSRouterDriver' });
  unmount();
  pickImage(lab(), onUpdate);
  fireEvent.change(screen.getByLabelText('Image'), { target: { value: image } });
  fireEvent.click(screen.getByRole('button', { name: 'Use it and stay on FRRRouterDriver' }));
  expect(onUpdate).toHaveBeenLastCalledWith({ image });
});

test('a pasted page is looked up, and its image is what is used', async () => {
  const onUpdate = jest.fn();
  pickImage(lab(), onUpdate, {
    image: 'acme/tool',
    page: 'https://hub.docker.com/r/acme/tool',
    versions: ['1.10', '1.9'],
  });
  const input = screen.getByLabelText('Image');
  fireEvent.change(input, { target: { value: 'https://hub.docker.com/r/acme/tool/tags' } });
  expect(screen.getByRole('button', { name: 'Use it' })).toBeDisabled();
  expect(await screen.findByText('Docker Hub has it.')).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'See it on Docker Hub' })).toHaveAttribute(
    'href',
    'https://hub.docker.com/r/acme/tool'
  );
  fireEvent.click(screen.getByRole('button', { name: '1.10' }));
  expect(input).toHaveValue('acme/tool:1.10');
  fireEvent.click(screen.getByRole('button', { name: 'Use it' }));
  expect(onUpdate).toHaveBeenCalledWith({ image: 'acme/tool:1.10' });
});

test('one that is not there says so and may be used, and Esc keeps the one there was', async () => {
  const onUpdate = jest.fn();
  pickImage(lab(), onUpdate, { image: 'acme/tool:7', state: 'missing', versions: ['1.10'] });
  fireEvent.change(screen.getByLabelText('Image'), { target: { value: 'acme/tool:7' } });
  expect(await screen.findByText('Docker Hub has it, but not as 7.')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Use it anyway' })).toBeEnabled();
  fireEvent.keyDown(document.body, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(onUpdate).not.toHaveBeenCalled();
});

test('an image built on site says which workers report it', async () => {
  const image = 'localhost/vyos-router:dev';
  const looked = (found) => {
    const view = pickImage(lab(), jest.fn(), {
      image,
      host: 'localhost',
      state: 'workers',
      built: 'deploy/custom_images/vyos',
      ...found,
    });
    fireEvent.change(screen.getByLabelText('Image'), { target: { value: image } });
    return view;
  };
  let view = looked({ workers: { have: ['w1', 'w2'], lack: [] } });
  expect(await screen.findByText('Built on site, and every worker has it.')).toBeInTheDocument();
  view.unmount();
  view = looked({ workers: { have: ['w1'], lack: ['w2', 'w3'] } });
  expect(
    await screen.findByText(
      'Built on site, and only w1 reports having it. A pod placed on w2 or w3 does not start.'
    )
  ).toBeInTheDocument();
  view.unmount();
  view = looked({ workers: { have: [], lack: ['w1', 'w2'] } });
  expect(
    await screen.findByText(
      'Built on site, and no worker reports having it. Build it from deploy/custom_images/vyos and import it on each worker, or push it to a private registry.'
    )
  ).toBeInTheDocument();
  // It is a warning and the image may still be used.
  screen.getAllByRole('button', { name: /^Use it/ }).forEach((b) => expect(b).toBeEnabled());
  view.unmount();
  // Somebody's own, with no folder to name, and a cluster that was not asked.
  view = looked({ built: '', workers: { have: [], lack: ['w1'] } });
  expect(
    await screen.findByText(
      'Built on site, and no worker reports having it. Import it on each worker, or push it to a private registry.'
    )
  ).toBeInTheDocument();
  view.unmount();
  looked({});
  expect(
    await screen.findByText(
      'Built on site and imported on each worker, so it cannot be looked up from here.'
    )
  ).toBeInTheDocument();
});

test('whose software an image is goes with it, in a registry too', async () => {
  const terms = "XRd is Cisco's software under Cisco's terms.";
  const image = 'reg.example/lab/xrd-router:24.4.2-4';
  pickImage(lab(), jest.fn(), { image, host: 'reg.example', registry: 'campus', terms });
  fireEvent.change(screen.getByLabelText('Image'), { target: { value: image } });
  expect(await screen.findByText(/It is in your private registry campus/)).toBeInTheDocument();
  expect(screen.getByText(terms)).toBeInTheDocument();
});

test('a plain host starts with the images of the plain router', () => {
  const plain = { name: 'LinuxRouterDriver', type: 'router', isDefault: true };
  const offers = offersFor(drivers[0], [...drivers, { ...plain, knownImages: ['alpine:3'] }], []);
  expect(offers).toEqual({ own: ['alpine:3'], others: [] });
});

test('the top of the panel says whether what is written is applied', () => {
  const standing = () => screen.getByRole('status').textContent;
  nodePanel(lab({ env: { A: '1' } }), () => {});
  expect(standing()).toBe('Applied');
  const name = screen.getByLabelText('Name');
  fireEvent.change(name, { target: { value: 'edge' } });
  expect(standing()).toBe('Not applied, press Enter');
  fireEvent.keyDown(name, { key: 'Escape' });
  expect(standing()).toBe('Applied');
  // One that cannot be, or is half written, is not for Enter to apply.
  fireEvent.change(name, { target: { value: 'h1' } });
  expect(standing()).toBe('Not applied yet');
  fireEvent.change(name, { target: { value: 'r1' } });
  fireEvent.click(screen.getByRole('button', { name: 'Add a variable' }));
  expect(standing()).toBe('Applied');
  fireEvent.change(screen.getAllByLabelText('Value').at(-1), { target: { value: 'x' } });
  expect(standing()).toBe('Not applied yet');
  fireEvent.change(screen.getAllByLabelText('Variable').at(-1), { target: { value: 'B' } });
  expect(standing()).toBe('Not applied, press Enter');
});

test('so does a link’s', () => {
  linkPanel(lab(), 0, () => {});
  expect(screen.getByText('Applied')).toBeInTheDocument();
  fireEvent.change(screen.getByLabelText('Delay'), { target: { value: '9ms' } });
  expect(screen.getByText('Not applied, press Enter')).toBeInTheDocument();
  fireEvent.keyDown(screen.getByLabelText('Delay'), { key: 'Escape' });
  expect(screen.getByText('Applied')).toBeInTheDocument();
});

test('a deploy is always asked about, with what somebody may see to before', () => {
  const onDeploy = jest.fn();
  const ask = (draft, warnings) => (
    <DeployQuestion
      namespace="lab"
      draft={draft}
      warnings={warnings}
      onDeploy={onDeploy}
      onCancel={() => {}}
    />
  );
  const { rerender } = render(ask(lab(), []));
  expect(screen.getByText('2 nodes and 2 links.')).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Deploy' }));
  expect(onDeploy).toHaveBeenCalledTimes(1);
  rerender(ask(lab(), [{ node: 'r1', kind: 'image', detail: 'Not tried.' }]));
  expect(screen.getByText('Not tried.')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Deploy anyway' })).toBeInTheDocument();
  rerender(ask({ ...lab(), links: [] }, []));
  expect(screen.getByText(/2 nodes and 0 links\./)).toBeInTheDocument();
  expect(screen.getByText(/No link on r1, h1\./)).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Show' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Deploy anyway' })).toBeInTheDocument();
});

test('a row is written once it is whole', () => {
  const onUpdate = jest.fn();
  nodePanel(lab({ env: { A: '1' } }), onUpdate);
  fireEvent.click(screen.getByRole('button', { name: 'Add a variable' }));
  const last = (label) => screen.getAllByLabelText(label).at(-1);
  fireEvent.change(last('Value'), { target: { value: 'x' } });
  fireEvent.blur(last('Value'));
  expect(onUpdate).not.toHaveBeenCalled();
  fireEvent.change(last('Variable'), { target: { value: 'B' } });
  fireEvent.blur(last('Variable'));
  expect(onUpdate).toHaveBeenCalledWith({ env: { A: '1', B: 'x' } });
});

test('a path written while its file uploads is kept', async () => {
  let done;
  global.fetch = jest.fn(
    () =>
      new Promise((resolve) => {
        done = () => resolve({ ok: true, json: async () => ({}) });
      })
  );
  const onUpdate = jest.fn();
  const { container } = nodePanel(lab(), onUpdate);
  fireEvent.click(screen.getByRole('button', { name: 'Add a file' }));
  const file = new File(['x'], 'frr.conf');
  // eslint-disable-next-line testing-library/no-container, testing-library/no-node-access
  fireEvent.change(container.querySelector('input[type=file]'), { target: { files: [file] } });
  const path = screen.getByLabelText('Path in the node');
  fireEvent.change(path, { target: { value: '/etc/frr/frr.conf' } });
  fireEvent.blur(path);
  expect(onUpdate).not.toHaveBeenCalled();
  done();
  await waitFor(() =>
    expect(onUpdate).toHaveBeenCalledWith({
      mounts: [{ file: 'frr.conf', mountTo: '/etc/frr/frr.conf' }],
    })
  );
});

test('what the panel does not show is named', () => {
  nodePanel(lab({ nodeSelector: { kvm: 'yes' } }), () => {});
  expect(screen.getByText(/in the JSON only: nodeSelector/)).toBeInTheDocument();
});

test('a link is written as the topology takes it, with what was emptied taken off', () => {
  const onUpdate = jest.fn();
  linkPanel(lab(), 0, onUpdate);
  const address = screen.getAllByLabelText('Addresses')[0];
  fireEvent.change(address, { target: { value: '10.0.0.1/30, fd00::1/64' } });
  fireEvent.change(screen.getByLabelText('Delay'), { target: { value: '' } });
  fireEvent.blur(address);
  expect(onUpdate.mock.calls[0][0]).toMatchObject({
    localIntf: 'eth1',
    peerIntf: 'eth1',
    localIp: ['10.0.0.1/30', 'fd00::1/64'],
    name: 'a',
    delay: '',
    kind: '',
  });
  fireEvent.change(screen.getByLabelText('Kind'), { target: { value: 'serial' } });
  expect(onUpdate.mock.calls[1][0].kind).toBe('serial');
});

test('a link to the external network leaves its interface to the network, and takes no kind', () => {
  const onUpdate = jest.fn();
  linkPanel(lab(), 1, onUpdate);
  expect(screen.getByText('Through ens18 of the worker.')).toBeInTheDocument();
  expect(screen.queryByLabelText('Kind')).toBeNull();
  const iface = screen.getByLabelText('Interface');
  fireEvent.change(iface, { target: { value: 'wan0' } });
  fireEvent.blur(iface);
  expect(onUpdate.mock.calls[0][0].localIntf).toBe('wan0');
  expect(onUpdate.mock.calls[0][0]).not.toHaveProperty('peerIntf');
});

test('replicas are told to share what is set, and a number not taken goes back', () => {
  const onUpdate = jest.fn(() => false);
  nodePanel(lab({ replicas: 3 }), onUpdate);
  expect(screen.getByText(/Its 3 replicas share all/)).toBeInTheDocument();
  const replicas = screen.getByLabelText('Replicas');
  fireEvent.change(replicas, { target: { value: '1' } });
  fireEvent.blur(replicas);
  expect(onUpdate).toHaveBeenCalledWith({ replicas: 1 });
  expect(replicas).toHaveValue('3');
});

test('a link offered is kept with its kind on Enter and dropped on Esc, wherever the focus is', () => {
  const onKeep = jest.fn();
  const onDrop = jest.fn();
  render(
    <LinkOffer
      title="r1 to h1"
      kinds={catalogue.kinds}
      at={{ x: 0, y: 0 }}
      onKeep={onKeep}
      onDrop={onDrop}
    />
  );
  expect(screen.getByLabelText('Default, cluster speed')).toHaveFocus();
  fireEvent.click(screen.getByLabelText('Serial, 1.544 Mbit/s'));
  fireEvent.keyDown(document.body, { key: 'Enter' });
  expect(onKeep).toHaveBeenCalledWith('serial');
  fireEvent.keyDown(document.body, { key: 'Escape' });
  expect(onDrop).toHaveBeenCalledTimes(1);
});

test('what the drawing lacks is named while it is little, and counted after', () => {
  const onPick = jest.fn();
  const onPlace = jest.fn();
  let draft = fromTopology(
    { nodes: ['a', 'b', 'c'].map((name) => ({ name, image: 'x', driver: 'HostDriver' })) },
    drivers
  );
  const { rerender } = render(<Gaps draft={draft} onPick={onPick} onPlace={onPlace} />);
  expect(screen.getByText(/No link on a, b, c\./)).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Show' }));
  expect(onPick).toHaveBeenCalledWith(['a-0', 'b-0', 'c-0']);
  draft = { ...draft, nodes: [...draft.nodes, { name: 'd', image: 'x' }] };
  draft = { ...draft, positions: { ...draft.positions, 'd-0': { x: 0, y: 0 } } };
  draft = updateNode(draft, 'a', { replicas: 6 }, { drivers });
  rerender(<Gaps draft={draft} onPick={onPick} onPlace={onPlace} />);
  expect(screen.getByText(/No link on 4 nodes\./)).toBeInTheDocument();
  expect(screen.getByText(/5 replicas of a not on the map yet\./)).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: 'Place' }));
  expect(onPlace).toHaveBeenCalledWith('a');
});

test('the palette offers the external network only where it is on', () => {
  const palette = (outside) => <Palette drivers={drivers} outside={outside} />;
  const { rerender } = render(palette(true));
  expect(screen.getByText('External network')).toBeInTheDocument();
  rerender(palette(false));
  expect(screen.queryByText('External network')).toBeNull();
  expect(screen.queryByText('Outside')).toBeNull();
  expect(screen.getByText('Routers')).toBeInTheDocument();
});

const started = () => {
  const topology = toTopology(lab());
  return startOf(topology, drivers);
};
const change = {
  phase: 'ok',
  told: true,
  modify: { update: { nodes: [{ name: 'r1', image: 'x:2' }] } },
  pods: [
    { pod: 'r1-0', change: 'recreated', why: 'the node changes: image', forgets: ['a on eth1'] },
    { pod: 'h1-0', change: 'kept', forgets: ['b on eth1'] },
  ],
  warnings: [],
};

test('a change is asked about with what it does to each pod', () => {
  const start = started();
  const onApply = jest.fn();
  render(
    <ApplyQuestion
      namespace="lab"
      draft={start.draft}
      start={start}
      check={change}
      onApply={onApply}
      onCancel={() => {}}
    />
  );
  const said = screen.getByRole('alertdialog').textContent;
  expect(said).toContain('1 node changes.');
  expect(said).toContain('r1 (image)');
  expect(said).toContain('r1-0 starts again (the node changes: image).');
  expect(said).toContain('r1-0 loses from its configuration: a on eth1.');
  expect(said).toContain('h1-0 loses from its configuration: b on eth1.');
  fireEvent.click(screen.getByText('Apply'));
  expect(onApply).toHaveBeenCalled();
});

test('the foot of the panel says what is to be applied and shows the pods that start again', () => {
  const start = started();
  const onPick = jest.fn();
  const { rerender } = render(<CheckBox check={change} start={start} onPick={onPick} />);
  expect(screen.getByRole('status').textContent).toMatch(
    /^Ready to apply1 node changes\.r1-0 starts again\. Show$/
  );
  fireEvent.click(screen.getByText('Show'));
  expect(onPick).toHaveBeenCalledWith(['r1-0']);
  rerender(<CheckBox check={{ phase: 'same', warnings: [] }} start={start} />);
  expect(screen.getByRole('status').textContent).toBe('Nothing to apply');
  rerender(<CheckBox check={{ phase: 'ok', warnings: [] }} start={{ runs: false }} />);
  expect(screen.getByRole('status').textContent).toBe('Ready to deploy');
});

test('a lab that runs keeps its placement', () => {
  const { rerender } = render(<LabPanel draft={lab()} runs={false} onPlacement={() => {}} />);
  expect(screen.getByLabelText('Placement')).not.toBeDisabled();
  rerender(<LabPanel draft={lab()} runs onPlacement={() => {}} />);
  expect(screen.getByLabelText('Placement')).toBeDisabled();
});

// What is applied on r1: two addresses, a process with its interface, a MAC.
const frr = {
  name: 'FRRRouterDriver',
  capabilities: [
    {
      id: 'L3Capable',
      label: 'Level 3: IP addressing',
      methods: [
        { name: 'set_ip', label: 'Add IP address' },
        { name: 'remove_ip', label: 'Remove IP address' },
      ],
    },
    {
      id: 'ISISCapable',
      label: 'IS-IS Routing',
      methods: [
        { name: 'isis_set_router', label: 'Run IS-IS' },
        { name: 'isis_add_interface', label: 'Add interface' },
      ],
    },
    { id: 'L2Capable', label: 'Level 2: links', methods: [{ name: 'set_mac', label: 'Set MAC' }] },
  ],
};
const applied = [
  ['set_ip', { iface: 'eth2', cidr: '10.0.2.1/24' }, { undo: { type: 'remove_ip' } }],
  ['set_ip', { iface: 'eth2', cidr: '10.0.3.1/24' }, { undo: { type: 'remove_ip' } }],
  ['isis_set_router', { net: '49.0001.00' }, { undo: { type: 'isis_remove_router' } }],
  ['isis_add_interface', { iface: 'eth1' }, { undo: { type: 'isis_remove_interface' } }],
  ['set_mac', { iface: 'eth1', mac: '02:00:00:00:00:01' }, { commands: ['ip link set eth1 x'] }],
].map(([type, action, more], i) => ({
  id: i + 1,
  pod_name: 'r1-0',
  action_type: type,
  action: { type, ...action },
  ...more,
}));
const configuration = (props = {}) => {
  const onTake = jest.fn();
  const view = render(
    <Configuration
      pod="r1-0"
      called="r1"
      rows={applied}
      ofLinks={0}
      driver={frr}
      kept
      standing={new Map()}
      onTake={onTake}
      {...props}
    />
  );
  return { onTake, ...view };
};
const rowOf = (text) => screen.getByText(text).closest('li');

test('where configuring is off what is applied is only read', () => {
  const standing = new Map([[1, { asked: true }]]);
  const { container } = configuration({ off: true, standing });
  expect(container.querySelector('summary').textContent).toBe('Configuration · 5');
  expect(
    screen.getByText(
      'Configuring through KubeNDT is off in this namespace. What is applied stays as it is.'
    )
  ).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /^Take away/ })).toBeNull();
  expect(screen.queryByRole('button', { name: /^Keep/ })).toBeNull();
  expect(screen.queryByText('Take all away')).toBeNull();
  expect(screen.queryByText('Goes on Apply.')).toBeNull();
  expect(screen.queryByText('With another driver it starts with none of this.')).toBeNull();
  expect(screen.queryByText(/is loaded from Operate/)).toBeNull();
  // What each runs is still there to read.
  expect(screen.getAllByRole('button', { name: /^What .* runs$/ })).toHaveLength(5);
});

test('a pod with nothing applied says so where configuring is off', () => {
  configuration({ off: true, rows: [] });
  expect(
    screen.getByText('Nothing applied on it. Configuring through KubeNDT is off in this namespace.')
  ).toBeInTheDocument();
});

test('what is applied on a pod is listed by capability, each with what it names', () => {
  const { container } = configuration({ open: true, ofLinks: 2 });
  expect(container.querySelector('summary').textContent).toBe('Configuration · 5');
  expect(container.querySelector('details').open).toBe(true);
  expect(
    [...container.querySelectorAll('section')].map((g) => g.getAttribute('aria-label'))
  ).toEqual(['Level 3: IP addressing', 'IS-IS Routing', 'Level 2: links']);
  expect(rowOf('eth2 · 10.0.3.1/24').textContent).toBe('Add IP addresseth2 · 10.0.3.1/24');
  expect(screen.getByText('The shaping of its links is set on each link.')).toBeInTheDocument();
  // The editor adds none: it says where more comes from.
  expect(
    screen.getByText('More is loaded from Operate, with Load network conf.')
  ).toBeInTheDocument();
  // Its eye shows the parameters, what it runs and how it goes.
  fireEvent.click(screen.getByLabelText('What Set MAC eth1 · 02:00:00:00:00:01 runs'));
  expect(rowOf('eth1 · 02:00:00:00:00:01').textContent).toContain('ip link set eth1 x');
  expect(rowOf('eth1 · 02:00:00:00:00:01').textContent).toContain('Nothing undoes it.');
  fireEvent.click(screen.getByLabelText('What Add IP address eth2 · 10.0.2.1/24 runs'));
  expect(rowOf('eth2 · 10.0.2.1/24').textContent).toContain('Taken away with Remove IP address.');
});

test('a row is taken away or kept on its own line, and a group all at once', () => {
  const { onTake, rerender } = configuration();
  fireEvent.click(screen.getByLabelText('Take away Add IP address eth2 · 10.0.3.1/24'));
  expect(onTake).toHaveBeenLastCalledWith([applied[1]], true);
  fireEvent.click(screen.getAllByText('Take all away')[0]);
  expect(onTake).toHaveBeenLastCalledWith([applied[0], applied[1]], true);
  // A group of one has no button for all.
  expect(screen.getAllByText('Take all away')).toHaveLength(2);

  // The process asked takes its interface, and the MAC starts the pod again.
  const standing = new Map([
    [2, { asked: true, restart: false }],
    [3, { asked: true, restart: false }],
    [4, { asked: false, by: 3 }],
    [5, { asked: true, restart: true }],
  ]);
  rerender(
    <Configuration
      pod="r1-0"
      called="r1"
      rows={applied}
      ofLinks={0}
      driver={frr}
      kept
      standing={standing}
      onTake={onTake}
    />
  );
  expect(screen.getByText(/^Configuration/).textContent).toBe('Configuration · 5, 4 going');
  expect(rowOf('eth2 · 10.0.3.1/24').textContent).toContain('Goes on Apply.');
  expect(rowOf('eth1').textContent).toContain('Goes with Run IS-IS.');
  expect(rowOf('eth1 · 02:00:00:00:00:01').textContent).toContain(
    'Goes on Apply, r1 starts again.'
  );
  expect(rowOf('eth1').querySelectorAll('button')).toHaveLength(1);
  fireEvent.click(screen.getByLabelText('Keep Add IP address eth2 · 10.0.3.1/24'));
  expect(onTake).toHaveBeenLastCalledWith([applied[1]], false);
  // What is left of a group is taken, and one all asked is kept.
  fireEvent.click(screen.getByText('Take all away'));
  expect(onTake).toHaveBeenLastCalledWith([applied[0]], true);
  fireEvent.click(screen.getByText('Keep all'));
  expect(onTake).toHaveBeenLastCalledWith([applied[2]], false);
});

test('a pod with none says so, a replica says whose it is, and another driver starts with none', () => {
  const { container, rerender, onTake } = configuration({ rows: [], ofLinks: 1 });
  expect(container.querySelector('details').open).toBe(false);
  expect(container.textContent).toBe(
    'ConfigurationNothing applied on it. Configuration is loaded from Operate, with Load network conf.The shaping of its links is set on each link.'
  );
  rerender(
    <Configuration
      pod="h-1"
      called="h-1"
      several
      rows={applied}
      ofLinks={0}
      driver={frr}
      kept={false}
      standing={new Map([[2, { asked: true }]])}
      onTake={onTake}
    />
  );
  expect(container.querySelector('summary').textContent).toBe('Configuration of h-1 · 5, 1 going');
  expect(screen.getByText('With another driver it starts with none of this.')).toBeInTheDocument();
  expect(screen.queryByText('Take all away')).toBeNull();
  expect(screen.queryByLabelText(/^(Take away|Keep) /)).toBeNull();
  expect(container.textContent).not.toContain('Goes on Apply');
});

test('the node panel shows the configuration of a pod that runs, and of no other', () => {
  const draft = lab();
  const props = {
    namespace: 'lab',
    draft,
    node: draft.nodes[0],
    catalogue,
    onUpdate: () => {},
    onDuplicate: () => {},
    onDelete: () => {},
    headers: () => ({}),
  };
  const { rerender } = render(<NodePanel {...props} />);
  expect(screen.queryByText(/^Configuration/)).toBeNull();
  rerender(
    <NodePanel
      {...props}
      configuration={{
        pod: 'r1-0',
        called: 'r1',
        rows: applied,
        ofLinks: 0,
        driver: frr,
        kept: true,
        standing: new Map(),
        onTake: () => {},
      }}
    />
  );
  expect(screen.getByText(/^Configuration/).textContent).toBe('Configuration · 5');
});

test('the configuration that goes is asked about and told at the foot, with the pods it restarts', () => {
  const start = started();
  const removed = ['r1: Add IP address eth2 · 10.0.3.1/24', 'h1: Set MAC eth1, with a restart'];
  const alone = {
    phase: 'ok',
    told: true,
    same: true,
    modify: {},
    pods: [],
    warnings: [],
    undo: { restart: ['h1-0'] },
  };
  const onPick = jest.fn();
  const { rerender } = render(
    <CheckBox check={alone} start={start} removed={removed} onPick={onPick} />
  );
  expect(screen.getByRole('status').textContent).toMatch(
    /^Ready to apply2 actions of the configuration go\.h1-0 starts again\. Show$/
  );
  fireEvent.click(screen.getByText('Show'));
  expect(onPick).toHaveBeenCalledWith(['h1-0']);
  // With a change of the topology, a pod that starts again for both is shown once.
  rerender(
    <CheckBox
      check={{ ...change, undo: { restart: ['r1-0'] } }}
      start={start}
      removed={removed}
      onPick={onPick}
    />
  );
  expect(screen.getByRole('status').textContent).toMatch(
    /^Ready to apply1 node changes\. 2 actions of the configuration go\.r1-0 starts again\. Show$/
  );
  rerender(
    <ApplyQuestion
      namespace="lab"
      draft={start.draft}
      start={start}
      check={alone}
      removed={removed}
      onApply={() => {}}
      onCancel={() => {}}
    />
  );
  const said = screen.getByRole('alertdialog').textContent;
  expect(said).toContain('2 actions of the configuration go.');
  expect(said).toContain('Configuration taken awayr1: Add IP address eth2 · 10.0.3.1/24');
  expect(said).toContain('h1-0 starts again (configuration that goes with a restart).');
  expect(said).toContain('The rest of their configuration is put back.');
});
