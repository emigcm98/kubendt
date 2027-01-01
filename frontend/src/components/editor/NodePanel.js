import React, { useRef, useState } from 'react';
import { API_BASE_URL } from '../../config';
import { NODE_ICONS, iconOf } from '../nodeIcons';
import { ReactComponent as CopyIcon } from '../../assets/images/icons/copy.svg';
import { ReactComponent as TrashIcon } from '../../assets/images/icons/trash.svg';
import { ReactComponent as UploadIcon } from '../../assets/images/icons/upload.svg';
import { ReactComponent as WarningIcon } from '../../assets/images/icons/warning.svg';
import { driverOf, nameProblem, typeOf } from './draft';
import { commandOf, commandText, driverLabel } from './names';
import { RowsField, SelectField, TextField } from './fields';
import Configuration from './Configuration';
import ImageField from './ImageField';
import SidePanel from './SidePanel';

const MAX_REPLICAS = 128;
const TYPES = [
  ['router', 'Routers'],
  ['switch', 'Switches'],
  ['host', 'Hosts'],
];

// What this panel shows of a node. The rest is written in the JSON.
const SHOWN = new Set([
  'name',
  'type',
  'driver',
  'image',
  'icon',
  'replicas',
  'env',
  'mounts',
  'commands',
  'readiness',
  'nodeName',
  'privileged',
  'devices',
  'expose',
]);

// Uploads a file to the namespace from a row of the node's files.
const Upload = ({ namespace, headers, onUploaded }) => {
  const input = useRef(null);
  const [error, setError] = useState('');
  const send = async (file) => {
    const body = new FormData();
    body.append('file', file);
    body.append('path', file.name);
    setError('');
    try {
      const res = await fetch(`${API_BASE_URL}/files/${namespace}/`, {
        method: 'POST',
        headers: headers(),
        body,
      });
      const data = await res.json().catch(() => null);
      if (!res.ok) throw new Error(data?.error || `HTTP ${res.status}`);
      onUploaded(file.name);
    } catch (err) {
      setError(err.message);
    }
  };
  return (
    <>
      <button
        type="button"
        className={`editor-icon-btn${error ? ' editor-icon-failed' : ''}`}
        title={error || 'Upload it to the namespace'}
        onClick={() => input.current.click()}
      >
        <UploadIcon className="app-icon" aria-hidden="true" />
      </button>
      <input
        ref={input}
        type="file"
        hidden
        onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = '';
          if (file) send(file);
        }}
      />
    </>
  );
};

const count = (n) => (n ? ` · ${n}` : '');

const NodePanel = ({
  namespace,
  draft,
  node,
  running,
  catalogue,
  // What is applied on the pod picked when it runs, as Configuration takes it.
  configuration,
  onUpdate,
  onDuplicate,
  onDelete,
  headers,
}) => {
  const { drivers, images, icons, files } = catalogue;
  const driver = driverOf(drivers, node);
  const type = typeOf(drivers, node);
  const iconText = (name) => icons?.icons?.find((i) => i.name === name)?.label || name;
  const others = Object.keys(node).filter((f) => !SHOWN.has(f));
  const startup =
    Object.keys(node.env || {}).length +
    (node.mounts?.length || 0) +
    (node.commands?.length ? 1 : 0) +
    (node.readiness?.length ? 1 : 0);
  const access =
    (node.nodeName ? 1 : 0) +
    (node.privileged ? 1 : 0) +
    (node.devices?.length || 0) +
    (node.expose?.length || 0);

  return (
    <SidePanel
      icon={<img src={iconOf({ type, icon: node.icon }).src} alt="" />}
      title={node.name}
      actions={
        <>
          <button type="button" className="editor-icon-btn" title="Duplicate" onClick={onDuplicate}>
            <CopyIcon className="app-icon" aria-hidden="true" />
          </button>
          <button
            type="button"
            className="editor-icon-btn editor-icon-danger"
            title={
              node.replicas > 1 ? 'Delete the node and its replicas (Del)' : 'Delete the node (Del)'
            }
            onClick={onDelete}
          >
            <TrashIcon className="app-icon" aria-hidden="true" />
          </button>
        </>
      }
    >
      <TextField
        label="Name"
        value={node.name}
        hint={running && 'With another name it is a new node, with no configuration.'}
        problemOf={(name) => nameProblem(draft, name, node.name)}
        onCommit={(name) => onUpdate({ name })}
      />
      <SelectField
        label="Driver"
        value={driver?.name || ''}
        onCommit={(name) => onUpdate({ driver: name })}
      >
        {!driver && <option value="">{node.driver || 'None'}</option>}
        {TYPES.map(([t, label]) => (
          <optgroup key={t} label={label}>
            {drivers
              .filter((d) => d.type === t)
              .map((d) => (
                <option key={d.name} value={d.name}>
                  {`${driverLabel(d.name)} (${d.name})`}
                </option>
              ))}
          </optgroup>
        ))}
      </SelectField>
      <ImageField
        node={node}
        namespace={namespace}
        driver={driver}
        drivers={drivers}
        images={images}
        onCommit={(image, brings) => onUpdate(brings ? { image, driver: brings } : { image })}
      />
      <div className="editor-pair">
        <SelectField label="Icon" value={node.icon || ''} onCommit={(icon) => onUpdate({ icon })}>
          <option value="">{`Default (${iconText(icons?.by_type?.[type] || type)})`}</option>
          {(icons?.icons || Object.keys(NODE_ICONS).map((name) => ({ name, label: name }))).map(
            (i) => (
              <option key={i.name} value={i.name}>
                {i.label}
              </option>
            )
          )}
        </SelectField>
        <TextField
          label="Replicas"
          value={String(node.replicas || 1)}
          title="How many pods of this node, each one a device of its own on the graph"
          problemOf={(n) =>
            /^\d+$/.test(n) && Number(n) >= 1 && Number(n) <= MAX_REPLICAS
              ? ''
              : `From 1 to ${MAX_REPLICAS}.`
          }
          onCommit={(n) => onUpdate({ replicas: Number(n) })}
        />
      </div>
      {node.replicas > 1 && (
        <p className="dlg-hint editor-warn">
          <WarningIcon className="app-icon" aria-hidden="true" />
          <span>
            {`Its ${node.replicas} replicas share all that is set here: image, files, variables. Each is a device of its own on the map, with its own links.`}
          </span>
        </p>
      )}

      <details className="editor-more">
        <summary>
          Startup<span>{count(startup)}</span>
        </summary>
        <RowsField
          label="Environment"
          add="Add a variable"
          rows={Object.entries(node.env || {}).map(([name, value]) => ({ name, value }))}
          blank={{ name: '', value: '' }}
          whole={(r) => !!r.name}
          onCommit={(rows) =>
            onUpdate({ env: Object.fromEntries(rows.map((r) => [r.name, r.value])) })
          }
        >
          {(row, set) => (
            <>
              <input
                className="dlg-input"
                aria-label="Variable"
                placeholder="NAME"
                value={row.name}
                onChange={(e) => set({ name: e.target.value.trim() })}
              />
              <input
                className="dlg-input"
                aria-label="Value"
                placeholder="value"
                value={row.value}
                onChange={(e) => set({ value: e.target.value })}
              />
            </>
          )}
        </RowsField>
        <RowsField
          label="Files"
          add="Add a file"
          rows={node.mounts || []}
          blank={{ file: '', mountTo: '' }}
          whole={(r) => !!r.file && !!r.mountTo}
          onCommit={(mounts) => onUpdate({ mounts })}
        >
          {(row, set) => (
            <div className="editor-mount">
              <div className="editor-row">
                <input
                  className="dlg-input"
                  aria-label="File of the namespace"
                  placeholder="file of the namespace"
                  list="editor-files"
                  value={row.file}
                  onChange={(e) => set({ file: e.target.value })}
                />
                <Upload
                  namespace={namespace}
                  headers={headers}
                  onUploaded={(file) => {
                    catalogue.readFiles();
                    set({ file }, true);
                  }}
                />
              </div>
              <input
                className="dlg-input"
                aria-label="Path in the node"
                placeholder="/path/in/the/node"
                value={row.mountTo}
                onChange={(e) => set({ mountTo: e.target.value.trim() })}
              />
            </div>
          )}
        </RowsField>
        <datalist id="editor-files">
          {files.map((f) => (
            <option key={f} value={f} />
          ))}
        </datalist>
        <TextField
          label="Command"
          value={commandText(node.commands)}
          placeholder="the image's own"
          title={'A shell line, or a JSON list as ["nginx", "-g", "daemon off;"]'}
          hint="In place of what the image runs. It has to stay running."
          onCommit={(line) => onUpdate({ commands: commandOf(line) })}
        />
        <TextField
          label="Ready when"
          value={commandText(node.readiness)}
          placeholder="its container runs"
          title="A command run in the node until it succeeds, which the deploy waits for"
          onCommit={(line) => onUpdate({ readiness: commandOf(line) })}
        />
      </details>

      <details className="editor-more">
        <summary>
          Placement and access<span>{count(access)}</span>
        </summary>
        <TextField
          label="Worker"
          value={node.nodeName || ''}
          placeholder="any"
          title="The name of the worker its pods run on"
          onCommit={(nodeName) => onUpdate({ nodeName })}
        />
        <label className="editor-check">
          <input
            type="checkbox"
            checked={!!node.privileged}
            onChange={(e) => onUpdate({ privileged: e.target.checked })}
          />
          Privileged
        </label>
        <RowsField
          label="Devices of the worker"
          add="Add a device"
          rows={node.devices || []}
          blank={{ path: '' }}
          whole={(r) => !!r.path}
          onCommit={(devices) => onUpdate({ devices })}
        >
          {(row, set) => (
            <input
              className="dlg-input"
              aria-label="Device"
              placeholder="/dev/kvm"
              value={row.path}
              onChange={(e) => set({ path: e.target.value.trim() })}
            />
          )}
        </RowsField>
        <RowsField
          label="Ports open on the workers"
          add="Add a port"
          rows={(node.expose || []).map((e) => ({
            port: String(e.port),
            protocol: e.protocol || 'tcp',
          }))}
          blank={{ port: '', protocol: 'tcp' }}
          whole={(r) => /^\d+$/.test(r.port)}
          onCommit={(rows) =>
            onUpdate({
              expose: rows.map((r) => ({
                port: Number(r.port),
                ...(r.protocol === 'udp' ? { protocol: 'udp' } : {}),
              })),
            })
          }
        >
          {(row, set) => (
            <>
              <input
                className="dlg-input"
                aria-label="Port"
                placeholder="80"
                value={row.port}
                onChange={(e) => set({ port: e.target.value.trim() })}
              />
              <select
                className="dlg-input"
                aria-label="Protocol"
                value={row.protocol}
                onChange={(e) => set({ protocol: e.target.value }, true)}
              >
                <option value="tcp">TCP</option>
                <option value="udp">UDP</option>
              </select>
            </>
          )}
        </RowsField>
      </details>
      {configuration && <Configuration {...configuration} />}
      {others.length > 0 && (
        <p className="dlg-hint">Also set, in the JSON only: {others.join(', ')}.</p>
      )}
    </SidePanel>
  );
};

export default NodePanel;
