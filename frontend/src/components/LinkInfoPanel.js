import React, { useEffect, useState } from 'react';
import { interfaceAddresses, sharedSubnet } from './addresses';
import './PodInfoPanel.css';
import './LinkInfoPanel.css';
import usePanelClose from './usePanelClose';
import { API_BASE_URL } from '../config';
import { useCounters, CountersRows } from './counters';
import { kindText, speedText } from './linkKinds';
import { ReactComponent as PcapIcon } from '../assets/images/icons/pcap.svg';
import { ReactComponent as SlidersIcon } from '../assets/images/icons/sliders.svg';
import { ReactComponent as TrashIcon } from '../assets/images/icons/trash.svg';
import { ReactComponent as LinkIcon } from '../assets/images/icons/link.svg';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import pcIcon from '../assets/images/nodes/host.svg';
import routerIcon from '../assets/images/nodes/router.svg';
import switchIcon from '../assets/images/nodes/switch.svg';
import externalIcon from '../assets/images/nodes/switch_gray.svg';

const ICONS = {
  host: pcIcon,
  router: routerIcon,
  switch: switchIcon,
  external: externalIcon,
};

// A shaping as one line, the way the Declared line words the link's own.
const shapingText = (s) =>
  [
    s.delay && `delay ${s.delay}${s.jitter ? ` ±${s.jitter}` : ''}`,
    s.loss && `loss ${s.loss}`,
    s.duplicate && `duplicate ${s.duplicate}`,
    s.corrupt && `corrupt ${s.corrupt}`,
    s.reorder && `reorder ${s.reorder}`,
    s.rate && `rate ${s.rate}`,
  ]
    .filter(Boolean)
    .join(', ') || s.qdisc;

const formatPodLabel = (nodeData) => {
  if (!nodeData) return '—';
  return nodeData.label || nodeData.name || '—';
};

const LinkInfoPanel = ({
  link,
  nodes = [],
  namespace,
  onClosePanel,
  onDeleteLink,
  onStartCapture,
  onStartTC,
  closeSignal,
  isBusy = false,
  linkKinds = null,
  onSetKind = null,
}) => {
  const [localInfo, setLocalInfo] = useState(null);
  const [peerInfo, setPeerInfo] = useState(null);
  // What KubeNDT Meshnet reports of the link, by pod. Empty with the stock one.
  const [daemon, setDaemon] = useState({});
  // A change of kind on its way: the kind picked, shown until the link says
  // it, and what the backend said of the last one.
  const [kindPending, setKindPending] = useState(false);
  const [kindChoice, setKindChoice] = useState(null);
  const [kindResult, setKindResult] = useState(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(null);
  const { isClosing, requestClose, handleAnimationEnd } = usePanelClose(onClosePanel, closeSignal);

  const sourceNode = nodes.find((n) => n.id === link?.source)?.data;
  const targetNode = nodes.find((n) => n.id === link?.target)?.data;

  const localIntf = link?.data?.localIntf;
  const peerIntf = link?.data?.peerIntf;
  const sourceIsExternal = sourceNode?.type === 'external';
  const targetIsExternal = targetNode?.type === 'external';

  // Counters of both ends, read while the panel is open.
  const countersA = useCounters(namespace, sourceIsExternal ? null : link?.source, !!link);
  const countersB = useCounters(namespace, targetIsExternal ? null : link?.target, !!link);

  useEffect(() => {
    const onKey = (e) => {
      if (e.key === 'Escape') requestClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [requestClose]);

  useEffect(() => {
    let aborted = false;
    const fetchInterface = async (podName, ifaceName) => {
      if (!podName || !ifaceName || !namespace) return null;
      try {
        const res = await fetch(
          `${API_BASE_URL}/pods/ips/${namespace}/${podName}?intf=${encodeURIComponent(ifaceName)}`
        );
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        const match = (data.interfaces || []).find((i) => i.interface === ifaceName);
        return match || null;
      } catch (err) {
        console.error(`❌ Error fetching ${podName}:${ifaceName}:`, err);
        throw err;
      }
    };

    // Read when the panel opens, so a shaping applied a moment ago shows.
    const fetchDaemon = async () => {
      try {
        const res = await fetch(`${API_BASE_URL}/network/links/${namespace}`);
        if (!res.ok) return {};
        const st = ((await res.json()).links || []).find((l) => l.uid === link.data?.uid);
        if (!st) return {};
        return {
          [st.node]: {
            state: st.nodeState,
            error: st.nodeError,
            shaping: st.nodeShaping,
            kindRate: st.nodeKindRate,
          },
          [st.peerNode]: {
            state: st.peerState,
            error: st.peerError,
            shaping: st.peerShaping,
            kindRate: st.peerKindRate,
          },
        };
      } catch (err) {
        return {};
      }
    };

    const load = async () => {
      setLoading(true);
      setError(null);
      setLocalInfo(null);
      setPeerInfo(null);
      setDaemon({});

      try {
        const [a, b, d] = await Promise.all([
          sourceIsExternal ? Promise.resolve(null) : fetchInterface(link.source, localIntf),
          targetIsExternal ? Promise.resolve(null) : fetchInterface(link.target, peerIntf),
          fetchDaemon(),
        ]);
        if (aborted) return;
        setLocalInfo(a);
        setPeerInfo(b);
        setDaemon(d);
      } catch (err) {
        if (!aborted) setError('Error loading link details');
      } finally {
        if (!aborted) setLoading(false);
      }
    };

    if (link) load();
    return () => {
      aborted = true;
    };
  }, [link, namespace, localIntf, peerIntf, sourceIsExternal, targetIsExternal]);

  // What the backend said of a change of kind stays with the link it was for,
  // and the kind picked gives way once the graph's refresh brings it.
  const linkId = link?.id;
  const linkKind = link?.data?.kind || '';
  useEffect(() => {
    setKindResult(null);
    setKindChoice(null);
  }, [linkId]);
  useEffect(() => {
    setKindChoice((choice) => (choice === linkKind ? null : choice));
  }, [linkKind]);

  if (!link) return null;

  const linkType = (() => {
    const a = sourceNode?.type || '?';
    const b = targetNode?.type || '?';
    const ordered = [a, b].sort();
    return `${ordered[0]} ↔ ${ordered[1]}`;
  })();

  const subnetMatch = sharedSubnet(interfaceAddresses(localInfo), interfaceAddresses(peerInfo));

  // "pod:iface ↔ pod:iface" shown as a body attribute (too long for the title).
  const endpointLabel = (nodeData, iface) => {
    const base = formatPodLabel(nodeData);
    return iface ? `${base}:${iface}` : base;
  };
  const linkPath = `${endpointLabel(sourceNode, localIntf)} ↔ ${endpointLabel(targetNode, peerIntf)}`;

  // How Meshnet wired this link, from GET /network/links. Absent for edges the
  // backend has not reported yet. The worker of each end is shown in its
  // endpoint block below.
  const realizationText =
    { veth: 'veth pair', vxlan: 'VXLAN tunnel', external: 'host uplink', pending: 'pending' }[
      link?.data?.realization
    ] || null;

  // Properties declared on the link in the topology, applied by the platform
  // on both ends after wiring. Where KubeNDT Meshnet reports the shaping each
  // end carries now, the ends say it and this line keeps the rest.
  const attrs = link?.data?.attributes;
  const shapingPerEnd =
    !sourceIsExternal && !targetIsExternal && Object.values(daemon).some((d) => d.state);
  const declaredText = attrs
    ? [
        !shapingPerEnd && attrs.delay && `delay ${attrs.delay}`,
        !shapingPerEnd && attrs.jitter && `jitter ${attrs.jitter}`,
        !shapingPerEnd && attrs.loss && `loss ${attrs.loss}`,
        !shapingPerEnd && attrs.bandwidth && `bandwidth ${attrs.bandwidth}`,
        attrs.mtu && `mtu ${attrs.mtu}`,
      ]
        .filter(Boolean)
        .join(', ')
    : null;

  // The link's kind. Where the cluster takes kinds and the account may change
  // the lab, the line is the control that changes it.
  const kinds = linkKinds?.kinds || [];
  const kind = link?.data?.kind || '';
  const kindRate = kinds.find((k) => k.name === kind)?.rate || '';
  const isUplink = sourceIsExternal || targetIsExternal;
  const canSetKind = !!onSetKind && !!linkKinds?.supported && !isUplink && kinds.length > 0;
  const changeKind = async (next) => {
    if (kindPending || next === (kindChoice ?? kind)) return;
    setKindPending(true);
    setKindResult(null);
    setKindChoice(next);
    const result = await onSetKind(link, next);
    setKindPending(false);
    setKindResult(result || null);
    if (result?.error) setKindChoice(null);
  };

  const renderEndpoint = (side, podName, nodeData, ifaceName, info, isExternal) => {
    const iconKey = nodeData?.type || 'host';
    const icon = ICONS[iconKey] || pcIcon;
    const stateKnown = info?.state === 'up' || info?.state === 'down';
    const isUp = info?.state === 'up';
    const canCapture = !isExternal && onStartCapture && podName && ifaceName;
    const canTC = !isExternal && onStartTC && podName && ifaceName;
    const reported = daemon[podName] || {};

    return (
      <div className={`link-endpoint link-endpoint-${side}`}>
        <div className="link-endpoint-header">
          <img src={icon} alt={iconKey} className="link-endpoint-icon" />
          <div className="link-endpoint-titles">
            <div className="link-endpoint-pod" title={podName}>
              {formatPodLabel(nodeData)}
            </div>
            <div className="link-endpoint-iface">
              <span className="link-endpoint-iface-name">{ifaceName || '—'}</span>
              {stateKnown && (
                <span className={`link-state-badge ${isUp ? 'badge-up' : 'badge-down'}`}>
                  {isUp ? 'UP' : 'DOWN'}
                </span>
              )}
            </div>
          </div>
        </div>

        {isExternal ? (
          <div className="link-endpoint-detail link-endpoint-external-hint">
            External uplink (host interface, no pod info)
          </div>
        ) : loading ? (
          <div className="link-endpoint-detail link-endpoint-loading">…</div>
        ) : (
          <>
            {link?.data?.workers?.[podName] && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">worker</span>
                <span className="link-detail-val">{link.data.workers[podName]}</span>
              </div>
            )}
            {info?.guestInterface && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">guest</span>
                <span className="link-detail-val link-detail-italic">{info.guestInterface}</span>
              </div>
            )}
            {(interfaceAddresses(info).length ? interfaceAddresses(info) : ['—']).map((addr, i) => (
              <div className="link-endpoint-detail" key={`${addr}-${i}`}>
                <span className="link-detail-key">{i === 0 ? 'IP' : ''}</span>
                <span className="link-detail-val" title={addr}>
                  {addr}
                </span>
              </div>
            ))}
            <div className="link-endpoint-detail">
              <span className="link-detail-key">MAC</span>
              <span className="link-detail-val link-detail-mono" title={info?.mac || ''}>
                {info?.mac || '—'}
              </span>
            </div>
            <div className="link-endpoint-detail">
              <span className="link-detail-key">MTU</span>
              <span
                className="link-detail-val"
                title={
                  link?.data?.maxMtus?.[podName]
                    ? `The worker carries at most ${link.data.maxMtus[podName]} over VXLAN`
                    : ''
                }
              >
                {info?.mtu || '—'}
                {link?.data?.maxMtus?.[podName] ? ` · max ${link.data.maxMtus[podName]}` : ''}
              </span>
            </div>
            {reported.state && reported.state !== 'up' && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">link</span>
                <span className="link-detail-val">{reported.state}</span>
              </div>
            )}
            {reported.shaping && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">shaping</span>
                <span
                  className="link-detail-val link-detail-wrap"
                  title="What this end sends, applied by KubeNDT Meshnet"
                >
                  {shapingText(reported.shaping)}
                </span>
              </div>
            )}
            {kindRate && reported.state && reported.kindRate !== kindRate && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">speed</span>
                <span
                  className="link-detail-val link-detail-wrap link-detail-error"
                  title="What this end sends is not held to the speed of the link's kind yet"
                >
                  {reported.kindRate ? speedText(reported.kindRate) : 'not applied'}
                </span>
              </div>
            )}
            {reported.error && (
              <div className="link-endpoint-detail">
                <span className="link-detail-key">error</span>
                <span className="link-detail-val link-detail-wrap link-detail-error">
                  {reported.error}
                </span>
              </div>
            )}
            <div className="link-endpoint-counters">
              <CountersRows samples={side === 'a' ? countersA : countersB} iface={ifaceName} />
            </div>
          </>
        )}

        {(canCapture || canTC) && (
          <div className="link-endpoint-actions">
            {canCapture && (
              <button
                className="link-capture-btn"
                onClick={() => onStartCapture(podName, ifaceName)}
                title={`Capture packets on ${podName}:${ifaceName}`}
              >
                <PcapIcon /> Capture
              </button>
            )}
            {canTC && (
              <button
                className="link-tc-btn"
                onClick={() => onStartTC(podName, ifaceName)}
                title={`Traffic control on ${podName}:${ifaceName}`}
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
    <div className="panel-wrapper">
      <div
        className={`pod-info-panel link-info-panel${isClosing ? ' is-closing' : ''}`}
        onAnimationEnd={handleAnimationEnd}
      >
        <div className="pod-panel-head">
          <h3 className="pod-panel-title">
            <LinkIcon className="link-info-title-icon" />
            <span className="pod-panel-name">
              {link?.data?.linkName ? link.data.linkName : 'Link'}
            </span>
          </h3>
          <div className="pod-panel-actions">
            {onDeleteLink && (
              <button
                className="delete-btn"
                onClick={() => onDeleteLink(link)}
                title={isBusy ? 'Operation in progress…' : 'Delete link (remove from topology)'}
                disabled={isBusy}
              >
                <TrashIcon className="app-icon" />
              </button>
            )}
            <span className="pod-panel-sep" />
            <button className="close-btn" onClick={requestClose} title="Close panel">
              <CloseIcon className="app-icon" />
            </button>
          </div>
        </div>

        <div className="pod-body link-info-body">
          <div className="pod-line">
            <span className="pod-label">Path:</span>
            <span className="pod-value" title={linkPath}>
              {linkPath}
            </span>
          </div>
          <div className="pod-line">
            <span className="pod-label">Type:</span>
            <span className="pod-value">{linkType}</span>
          </div>
          {realizationText && (
            <div className="pod-line">
              <span className="pod-label">Realization:</span>
              <span className="pod-value">{realizationText}</span>
            </div>
          )}
          {(kind || canSetKind) && (
            <div className="pod-line">
              <span className="pod-label">Kind:</span>
              {canSetKind ? (
                <select
                  // Not disabled while its own change is on its way: a native
                  // select disabled from its change event can hold the next
                  // click. A second pick meanwhile is ignored.
                  className={`link-kind-select${kindPending ? ' is-pending' : ''}`}
                  value={kindChoice ?? kind}
                  disabled={isBusy}
                  aria-busy={kindPending}
                  onChange={(e) => changeKind(e.target.value)}
                  title="What the cable is: its speed, under any shaping on the link"
                >
                  <option value="">None</option>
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
          )}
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
          {declaredText && (
            <div className="pod-line">
              <span className="pod-label">Declared:</span>
              <span className="pod-value" title="Applied on both ends after wiring">
                {declaredText}
              </span>
            </div>
          )}
          {link.data?.uid !== undefined && link.data?.uid !== null && (
            <div className="pod-line">
              <span className="pod-label">UID:</span>
              <span className="pod-value">{String(link.data.uid)}</span>
            </div>
          )}
          {subnetMatch !== null && (
            <div className="pod-line">
              <span className="pod-label">Subnet:</span>
              <span
                className={`pod-value link-subnet ${subnetMatch ? 'subnet-ok' : 'subnet-diff'}`}
              >
                {subnetMatch ? 'shared ✓' : 'none shared ✗'}
              </span>
            </div>
          )}

          {error && <p className="links-error">{error}</p>}

          <div className="link-endpoints">
            {renderEndpoint('a', link.source, sourceNode, localIntf, localInfo, sourceIsExternal)}
            <div className="link-endpoints-connector" />
            {renderEndpoint('b', link.target, targetNode, peerIntf, peerInfo, targetIsExternal)}
          </div>
        </div>
      </div>
    </div>
  );
};

export default LinkInfoPanel;
