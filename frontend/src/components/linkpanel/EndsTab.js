import React from 'react';
import { interfaceAddresses } from '../addresses';
import { CountersRows } from '../counters';
import { endIcon, endLabel, shapingText } from './ends';
import { ReactComponent as PcapIcon } from '../../assets/images/icons/pcap.svg';
import { ReactComponent as SlidersIcon } from '../../assets/images/icons/sliders.svg';

// The interface at each end of the link, one block each and both in sight:
// a link is read by comparing them.
const EndsTab = ({ ends, loading, error, onStartCapture, onStartTC }) => {
  const block = (end) => {
    const stateKnown = end.info?.state === 'up' || end.info?.state === 'down';
    const isUp = end.info?.state === 'up';
    const canCapture = !end.external && onStartCapture && end.pod && end.iface;
    const canTC = !end.external && onStartTC && end.pod && end.iface;
    const addresses = interfaceAddresses(end.info);
    return (
      <div className={`link-endpoint link-endpoint-${end.side}`}>
        <div className="link-endpoint-header">
          <img
            src={endIcon(end.node)}
            alt={end.node?.type || 'host'}
            className="link-endpoint-icon"
          />
          <div className="link-endpoint-titles">
            <div className="link-endpoint-pod" title={end.pod}>
              {endLabel(end.node)}
            </div>
            <div className="link-endpoint-iface">
              <span className="link-endpoint-iface-name">{end.iface || '—'}</span>
              {stateKnown && (
                <span className={`link-state-badge ${isUp ? 'badge-up' : 'badge-down'}`}>
                  {isUp ? 'UP' : 'DOWN'}
                </span>
              )}
            </div>
          </div>
        </div>

        {end.external ? (
          <div className="link-endpoint-detail link-endpoint-external-hint">
            External uplink (host interface, no pod info)
          </div>
        ) : loading ? (
          <div className="link-endpoint-detail link-endpoint-loading">…</div>
        ) : (
          <>
            {end.worker && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">worker</span>
                <span className="link-detail-val">{end.worker}</span>
              </div>
            )}
            {end.info?.guestInterface && end.info.guestInterface !== end.iface && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">guest</span>
                <span className="link-detail-val link-detail-italic">
                  {end.info.guestInterface}
                </span>
              </div>
            )}
            {(addresses.length ? addresses : ['—']).map((addr, i) => (
              <div className="link-endpoint-detail" key={`${addr}-${i}`}>
                <span className="link-detail-key">{i === 0 ? 'IP' : ''}</span>
                <span className="link-detail-val" title={addr}>
                  {addr}
                </span>
              </div>
            ))}
            <div className="link-endpoint-detail">
              <span className="link-detail-key">MAC</span>
              <span className="link-detail-val link-detail-mono" title={end.info?.mac || ''}>
                {end.info?.mac || '—'}
              </span>
            </div>
            <div className="link-endpoint-detail">
              <span className="link-detail-key">MTU</span>
              <span
                className="link-detail-val"
                title={end.maxMtu ? `The worker carries at most ${end.maxMtu} over VXLAN` : ''}
              >
                {end.info?.mtu || '—'}
                {end.maxMtu ? ` · max ${end.maxMtu}` : ''}
              </span>
            </div>
            {end.reported.shaping && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">shaping</span>
                <span
                  className="link-detail-val link-detail-wrap"
                  title="What this end sends, applied by KubeNDT Meshnet"
                >
                  {shapingText(end.reported.shaping)}
                </span>
              </div>
            )}
            {end.faults.map((f) => (
              <div className="link-endpoint-detail" key={f.key}>
                <span className="link-detail-key">{f.key}</span>
                <span
                  className={`link-detail-val link-detail-wrap${f.bad ? ' link-detail-error' : ''}`}
                  title={f.title}
                >
                  {f.text}
                </span>
              </div>
            ))}
            <div className="link-endpoint-counters">
              <CountersRows samples={end.counters} iface={end.iface} />
            </div>
          </>
        )}

        {(canCapture || canTC) && (
          <div className="link-endpoint-actions">
            {canCapture && (
              <button
                className="link-capture-btn"
                onClick={() => onStartCapture(end.pod, end.iface)}
                title={`Capture packets on ${end.pod}:${end.iface}`}
              >
                <PcapIcon /> Capture
              </button>
            )}
            {canTC && (
              <button
                className="link-tc-btn"
                onClick={() => onStartTC(end.pod, end.iface)}
                title={`Traffic control on ${end.pod}:${end.iface}`}
              >
                <SlidersIcon /> Traffic control
              </button>
            )}
          </div>
        )}
      </div>
    );
  };

  return (
    <>
      {error && <p className="links-error">{error}</p>}
      <div className="link-endpoints">
        {block(ends[0])}
        <div className="link-endpoints-connector" />
        {block(ends[1])}
      </div>
    </>
  );
};

export default EndsTab;
