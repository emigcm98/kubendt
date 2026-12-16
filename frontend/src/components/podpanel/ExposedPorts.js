import React, { useCallback, useEffect, useState } from 'react';
import { API_BASE_URL } from '../../config';

// Where a port open on the workers is reached: the pod's worker and the port
// the cluster picked. Any other worker's address answers on it too.
export const exposedAddress = (p) => `${p.host || 'worker'}:${p.nodePort}`;

// A TCP port opens in the browser, by https on the ports that speak it.
export const exposedLink = (p) =>
  p.protocol === 'tcp' && p.host
    ? `${[443, 8443].includes(p.port) ? 'https' : 'http'}://${p.host}:${p.nodePort}`
    : null;

// The pod's ports opened on the workers, a group of the State tab, and the
// form to open one for the accounts that may. Read from the pods' listing,
// which also says who may.
const ExposedPorts = ({ namespace, pod, isBusy }) => {
  const [ports, setPorts] = useState(pod.exposed || []);
  const [allowed, setAllowed] = useState(false);
  const [port, setPort] = useState('');
  const [protocol, setProtocol] = useState('tcp');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  const read = useCallback(async () => {
    try {
      const res = await fetch(`${API_BASE_URL}/pods/${namespace}`);
      if (!res.ok) return;
      const data = await res.json();
      setAllowed(!!data.exposePorts);
      setPorts((data.pods || []).find((p) => p.name === pod.name)?.exposed || []);
    } catch {
      // The row keeps what it had.
    }
  }, [namespace, pod.name]);

  useEffect(() => {
    setError('');
    setPort('');
    read();
  }, [read]);

  const call = async (path, options) => {
    if (pending) return;
    setPending(true);
    setError('');
    try {
      const res = await fetch(
        `${API_BASE_URL}/pods/expose/${namespace}/${pod.name}${path}`,
        options
      );
      if (!res.ok) {
        const data = await res.json().catch(() => null);
        setError(data?.error || `HTTP ${res.status}`);
      } else {
        setPort('');
      }
    } catch (err) {
      setError(err.message);
    }
    setPending(false);
    read();
  };

  const number = Number(port);
  const valid = Number.isInteger(number) && number >= 1 && number <= 65535;
  const open = (e) => {
    e.preventDefault();
    if (!valid) return;
    call('', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ port: number, protocol }),
    });
  };

  if (!allowed && ports.length === 0) return null;
  return (
    <div className="state-group">
      <div className="state-group-title">Exposed ports</div>
      <div className="state-section exposed-ports">
        {ports.length === 0 && <p className="state-empty">None</p>}
        {ports.map((p) => {
          const link = exposedLink(p);
          return (
            <div key={`${p.port}/${p.protocol}`} className="state-row exposed-port">
              <span className="exposed-port-name">{`${p.port}/${p.protocol}`}</span>
              {link ? (
                <a href={link} target="_blank" rel="noopener noreferrer">
                  {exposedAddress(p)}
                </a>
              ) : (
                <span>{exposedAddress(p)}</span>
              )}
              {allowed && (
                <button
                  type="button"
                  className="pod-value-more"
                  disabled={pending || isBusy}
                  title={`Close port ${p.port}/${p.protocol} on the workers`}
                  onClick={() => call(`/${p.port}?protocol=${p.protocol}`, { method: 'DELETE' })}
                >
                  close
                </button>
              )}
            </div>
          );
        })}
        {allowed && (
          <form className="state-row exposed-port-form" onSubmit={open}>
            <input
              className="exposed-port-input"
              type="number"
              min="1"
              max="65535"
              placeholder="port"
              aria-label="Port to expose"
              value={port}
              disabled={pending || isBusy}
              onChange={(e) => setPort(e.target.value)}
            />
            <select
              className="link-kind-select exposed-port-protocol"
              aria-label="Protocol"
              value={protocol}
              disabled={pending || isBusy}
              onChange={(e) => setProtocol(e.target.value)}
            >
              <option value="tcp">tcp</option>
              <option value="udp">udp</option>
            </select>
            <button
              type="submit"
              className="link-tc-btn exposed-port-open"
              disabled={!valid || pending || isBusy}
              title="Open this port of the pod on a port of the workers, which the cluster picks. It has no login: whoever reaches a worker reaches it."
            >
              Expose
            </button>
          </form>
        )}
        {error && <p className="link-detail-error exposed-port-error">{error}</p>}
      </div>
    </div>
  );
};

export default ExposedPorts;
