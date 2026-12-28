import React, { useEffect, useState } from 'react';
import { interfaceAddresses, sharedSubnet } from './addresses';
import './PodInfoPanel.css';
import './LinkInfoPanel.css';
import usePanelClose from './usePanelClose';
import { API_BASE_URL } from '../config';
import { useCounters } from './counters';
import SummaryTab from './linkpanel/SummaryTab';
import EndsTab from './linkpanel/EndsTab';
import { endFaults, endLabel } from './linkpanel/ends';
import { ReactComponent as TrashIcon } from '../assets/images/icons/trash.svg';
import { ReactComponent as LinkIcon } from '../assets/images/icons/link.svg';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';

const LINK_INFO_TAB_KEY_PREFIX = 'kubendt.linkInfoPanel.activeTab.';
const TABS = [
  ['summary', 'Summary', 'The link and its two ends at a glance'],
  ['interfaces', 'Interfaces', 'The interface at each end: addresses, MTU, shaping, counters'],
];
const VALID_TABS = new Set(TABS.map(([id]) => id));

// The link panel: a header, two tabs, and the state they share (what was read
// of each end, a change of kind on its way). Each tab's markup lives in
// ./linkpanel.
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

  const [activeTab, setActiveTabRaw] = useState(() => {
    try {
      const stored = sessionStorage.getItem(LINK_INFO_TAB_KEY_PREFIX + (namespace || ''));
      return stored && VALID_TABS.has(stored) ? stored : 'summary';
    } catch {
      return 'summary';
    }
  });
  const setActiveTab = (tab) => {
    setActiveTabRaw(tab);
    try {
      sessionStorage.setItem(LINK_INFO_TAB_KEY_PREFIX + (namespace || ''), tab);
    } catch {
      /* sessionStorage unavailable, ignore */
    }
  };

  const sourceNode = nodes.find((n) => n.id === link?.source)?.data;
  const targetNode = nodes.find((n) => n.id === link?.target)?.data;

  const localIntf = link?.data?.localIntf;
  const peerIntf = link?.data?.peerIntf;
  const sourceIsExternal = sourceNode?.type === 'external';
  const targetIsExternal = targetNode?.type === 'external';

  // Counters of both ends, read only while their tab shows.
  const counting = !!link && activeTab === 'interfaces';
  const countersA = useCounters(namespace, sourceIsExternal ? null : link?.source, counting);
  const countersB = useCounters(namespace, targetIsExternal ? null : link?.target, counting);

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
    const base = endLabel(nodeData);
    return iface ? `${base}:${iface}` : base;
  };
  const linkPath = `${endpointLabel(sourceNode, localIntf)} ↔ ${endpointLabel(targetNode, peerIntf)}`;

  // How Meshnet wired this link, from GET /network/links. Absent for edges the
  // backend has not reported yet. The worker of each end is shown in its
  // block.
  const realizationText =
    { veth: 'veth pair', vxlan: 'VXLAN tunnel', external: 'host uplink', pending: 'pending' }[
      link?.data?.realization
    ] || null;

  // Properties declared on the link in the topology, applied by the platform
  // on both ends after wiring. Where KubeNDT Meshnet reports the shaping each
  // end carries now, the ends say it (their tab in full, a word on their row
  // here) and this line keeps the rest.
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

  // What both tabs show of each end, derived once.
  const end = (side, pod, node, iface, info, external, counters) => {
    const reported = daemon[pod] || {};
    return {
      side,
      pod,
      node,
      iface,
      info,
      external,
      counters,
      reported,
      faults: external ? [] : endFaults(reported, kindRate),
      worker: link.data?.workers?.[pod],
      maxMtu: link.data?.maxMtus?.[pod],
    };
  };
  const ends = [
    end('a', link.source, sourceNode, localIntf, localInfo, sourceIsExternal, countersA),
    end('b', link.target, targetNode, peerIntf, peerInfo, targetIsExternal, countersB),
  ];

  return (
    <div className="panel-wrapper">
      <div
        // One height on both tabs, the node panel's, so the frame does not
        // move when the tab changes.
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
                title={isBusy ? 'The lab is being changed…' : 'Delete link (remove from topology)'}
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

        <div className="pod-tabs">
          {TABS.map(([id, label, title]) => (
            <div
              key={id}
              className={`pod-tab ${activeTab === id ? 'active' : ''}`}
              onClick={() => setActiveTab(id)}
              title={title}
            >
              {label}
            </div>
          ))}
        </div>

        <div className="pod-body link-info-body">
          {activeTab === 'summary' && (
            <SummaryTab
              link={link}
              ends={ends}
              loading={loading}
              error={error}
              path={linkPath}
              type={linkType}
              realization={realizationText}
              declared={declaredText}
              subnetMatch={subnetMatch}
              kinds={kinds}
              kind={kind}
              shownKind={kindChoice ?? kind}
              canSetKind={canSetKind}
              kindPending={kindPending}
              kindResult={kindResult}
              onChangeKind={changeKind}
              isBusy={isBusy}
              onStartCapture={onStartCapture}
              onStartTC={onStartTC}
            />
          )}
          {activeTab === 'interfaces' && (
            <EndsTab
              ends={ends}
              loading={loading}
              error={error}
              onStartCapture={onStartCapture}
              onStartTC={onStartTC}
            />
          )}
        </div>
      </div>
    </div>
  );
};

export default LinkInfoPanel;
