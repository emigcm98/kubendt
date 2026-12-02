import React from 'react';
import { interfaceAddresses } from '../addresses';
import { NO_KIND_TEXT, kindText } from '../linkKinds';
import { endIcon, endLabel } from './ends';
import { ReactComponent as PcapIcon } from '../../assets/images/icons/pcap.svg';
import { ReactComponent as SlidersIcon } from '../../assets/images/icons/sliders.svg';

// The link at a glance: what it is, and a row per end with its state, its
// first address and the two things done most on it. What is wrong with an end
// shows here too, so a fault is never behind the other tab. Every link has
// the same lines, a dash where one has nothing to say, so the card is as tall
// on one link as on the next.
const SummaryTab = ({
  link,
  ends,
  loading,
  error,
  path,
  type,
  realization,
  declared,
  subnetMatch,
  kinds,
  kind,
  shownKind,
  canSetKind,
  kindPending,
  kindResult,
  onChangeKind,
  isBusy,
  onStartCapture,
  onStartTC,
}) => {
  const endRow = (end) => {
    const addresses = interfaceAddresses(end.info);
    const stateKnown = end.info?.state === 'up' || end.info?.state === 'down';
    const isUp = end.info?.state === 'up';
    const where = `${end.pod}:${end.iface}`;
    const canAct = !end.external && end.pod && end.iface;
    return (
      <div className="link-end-row" key={end.side}>
        <img src={endIcon(end.node)} alt={end.node?.type || 'host'} className="link-end-icon" />
        <div className="link-end-main">
          <div className="link-end-title">
            <span className="link-end-name" title={end.pod}>
              {endLabel(end.node)}
            </span>
            <span className="link-endpoint-iface-name">{end.iface || '—'}</span>
            {stateKnown && (
              <span className={`link-state-badge ${isUp ? 'badge-up' : 'badge-down'}`}>
                {isUp ? 'UP' : 'DOWN'}
              </span>
            )}
          </div>
          <div className="link-end-address">
            {end.external
              ? 'External uplink'
              : loading
                ? '…'
                : [
                    addresses[0] || '—',
                    addresses.length > 1 && `+${addresses.length - 1}`,
                    end.reported.shaping && 'shaped',
                  ]
                    .filter(Boolean)
                    .join(' · ')}
          </div>
          {end.faults.map((f) => (
            <div
              className={`link-end-fault${f.bad ? ' link-end-fault-bad' : ''}`}
              key={f.key}
              title={f.title}
            >
              {f.key === 'error' ? f.text : `${f.key} ${f.text}`}
            </div>
          ))}
        </div>
        {canAct && (onStartCapture || onStartTC) && (
          <div className="link-end-actions">
            {onStartCapture && (
              <button
                className="link-end-btn link-end-capture"
                onClick={() => onStartCapture(end.pod, end.iface)}
                title={`Capture packets on ${where}`}
                aria-label={`Capture packets on ${where}`}
              >
                <PcapIcon />
              </button>
            )}
            {onStartTC && (
              <button
                className="link-end-btn link-end-tc"
                onClick={() => onStartTC(end.pod, end.iface)}
                title={`Traffic control on ${where}`}
                aria-label={`Traffic control on ${where}`}
              >
                <SlidersIcon />
              </button>
            )}
          </div>
        )}
      </div>
    );
  };

  return (
    <>
      <div className="pod-line">
        <span className="pod-label">Path:</span>
        <span className="pod-value" title={path}>
          {path}
        </span>
      </div>
      <div className="pod-line">
        <span className="pod-label">Type:</span>
        <span className="pod-value">{type}</span>
      </div>
      <div className="pod-line">
        <span className="pod-label">Realization:</span>
        <span className="pod-value">{realization || '—'}</span>
      </div>
      <div className="pod-line link-kind-line">
        <span className="pod-label">Kind:</span>
        {canSetKind ? (
          <select
            // Not disabled while its own change is on its way: a native
            // select disabled from its change event can hold the next
            // click. A second pick meanwhile is ignored.
            className={`link-kind-select${kindPending ? ' is-pending' : ''}`}
            value={shownKind}
            disabled={isBusy}
            aria-busy={kindPending}
            onChange={(e) => onChangeKind(e.target.value)}
            title="What the cable is: its speed, under any shaping on the link. The default carries whatever the cluster gives."
          >
            <option value="">{NO_KIND_TEXT}</option>
            {kinds.map((k) => (
              <option key={k.name} value={k.name}>
                {kindText(kinds, k.name)}
              </option>
            ))}
          </select>
        ) : (
          <span className="pod-value">{kindText(kinds, kind)}</span>
        )}
      </div>
      {kindResult?.error && (
        <div className="pod-line">
          <span className="pod-label" />
          <span className="pod-value link-detail-error">{kindResult.error}</span>
        </div>
      )}
      {(kindResult?.warnings || []).map((w) => (
        <div className="pod-line" key={w}>
          <span className="pod-label" />
          <span className="pod-value link-kind-warning">{w}</span>
        </div>
      ))}
      <div className="pod-line">
        <span className="pod-label">Declared:</span>
        <span className="pod-value" title={declared ? 'Applied on both ends after wiring' : ''}>
          {declared || '—'}
        </span>
      </div>
      <div className="pod-line">
        <span className="pod-label">UID:</span>
        <span className="pod-value">
          {link.data?.uid !== undefined && link.data?.uid !== null ? String(link.data.uid) : '—'}
        </span>
      </div>
      <div className="pod-line">
        <span className="pod-label">Subnet:</span>
        {subnetMatch === null ? (
          <span className="pod-value" title="An end has no address to compare">
            —
          </span>
        ) : (
          <span className={`pod-value link-subnet ${subnetMatch ? 'subnet-ok' : 'subnet-diff'}`}>
            {subnetMatch ? 'shared ✓' : 'none shared ✗'}
          </span>
        )}
      </div>

      {error && <p className="links-error">{error}</p>}

      <div className="link-end-rows">{ends.map(endRow)}</div>
    </>
  );
};

export default SummaryTab;
