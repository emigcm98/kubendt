import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import AlertModal from '../components/AlertModal';
import AppHeader from '../components/AppHeader';
import BrandMark from '../components/BrandMark';
import { API_BASE_URL } from '../config';
import { useAuth } from '../auth/AuthContext';
import '../components/NamespaceNavbar.css';
import './StatePage.css';
import { ReactComponent as ClusterIcon } from '../assets/images/icons/cluster.svg';
import { ReactComponent as TopologyIcon } from '../assets/images/icons/topology.svg';
import { ReactComponent as RefreshIcon } from '../assets/images/icons/refresh.svg';
import { ReactComponent as CopyIcon } from '../assets/images/icons/copy.svg';
import { ReactComponent as CloseIcon } from '../assets/images/icons/close.svg';
import { ReactComponent as TrashIcon } from '../assets/images/icons/trash.svg';
import { copyToClipboard } from '../components/clipboard';

// What each role is to KubeNDT, in the words of the table.
const ROLE_LABELS = {
  namespace: 'Namespace',
  node: 'Node',
  pod: 'Pod',
  topology: 'Links',
  'exposed-port': 'Exposed port',
  env: 'Environment',
  file: 'File',
  folder: 'Folder',
  mount: 'Deleted file, mounted',
  history: 'History',
  layout: 'Layout',
  'layout-attic': 'Layout kept',
  lock: 'Lock',
  claim: 'Pod claim',
  edit: 'Edit',
  'iface-counts': 'Interface counts',
  user: 'User',
  token: 'API token',
  'session-key': 'Session key',
  registry: 'Registry',
  'pull-secret': 'Registry access',
  other: 'Other',
};

const ROLE_ORDER = Object.keys(ROLE_LABELS);

export const roleLabel = (role) => ROLE_LABELS[role] || role;

export const formatSize = (b) => {
  if (!(b > 0)) return '0 B';
  if (b >= 1e6) return `${(b / 1e6).toFixed(1)} MB`;
  if (b >= 1e3) return `${(b / 1e3).toFixed(1)} kB`;
  return `${b} B`;
};

export const formatAge = (iso, now = Date.now()) => {
  if (!iso) return '';
  const s = Math.max(0, Math.floor((now - new Date(iso).getTime()) / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
};

// Every object KubeNDT creates or uses, in one namespace or across the
// cluster, each told for what it is. Read-only, kubectl get from the UI, but
// for the orphans: what the backend marks as left over the owner may delete.
const StateView = ({ namespace }) => {
  const navigate = useNavigate();
  const auth = useAuth();
  const [namespaces, setNamespaces] = useState(null);
  const [error, setError] = useState('');
  const [picked, setPicked] = useState('');
  const [role, setRole] = useState('');
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState(null);
  const [detail, setDetail] = useState(null);
  const [detailError, setDetailError] = useState('');
  const [copied, setCopied] = useState(false);
  const [orphansOnly, setOrphansOnly] = useState(false);
  const [deleting, setDeleting] = useState(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const mayDelete = !auth.enabled || auth.role === 'owner';

  // The answer of a view that is gone is dropped: the cluster's listing takes
  // longer than a namespace's and would land on the page that replaced it.
  const mounted = useRef(true);
  useEffect(
    () => () => {
      mounted.current = false;
    },
    []
  );
  const load = useCallback(async () => {
    setError('');
    try {
      const res = await fetch(
        namespace ? `${API_BASE_URL}/state/${namespace}` : `${API_BASE_URL}/state`
      );
      const data = await res.json().catch(() => null);
      if (!mounted.current) return;
      if (!res.ok) throw new Error(data?.error || `Error ${res.status}`);
      if (namespace) {
        setNamespaces([{ name: namespace, role: data.role, objects: data.objects || [] }]);
      } else {
        setNamespaces(Array.isArray(data.namespaces) ? data.namespaces : []);
      }
    } catch (e) {
      if (!mounted.current) return;
      setError(e.message || 'Could not read the state');
      // What was read before stays under the error, a first load has nothing.
      setNamespaces((prev) => prev || []);
    }
  }, [namespace]);

  useEffect(() => {
    load();
  }, [load]);

  useEffect(() => {
    if (!selected) {
      setDetail(null);
      setDetailError('');
      return undefined;
    }
    let stopped = false;
    setDetail(null);
    setDetailError('');
    setCopied(false);
    (async () => {
      try {
        const res = await fetch(
          `${API_BASE_URL}/state/${encodeURIComponent(selected.namespace || selected.name)}/${selected.kind.toLowerCase()}/${encodeURIComponent(selected.name)}`
        );
        const data = await res.json().catch(() => null);
        if (!res.ok) throw new Error(data?.error || `Error ${res.status}`);
        if (!stopped) setDetail(data);
      } catch (e) {
        if (!stopped) setDetailError(e.message || 'Could not read the object');
      }
    })();
    return () => {
      stopped = true;
    };
  }, [selected]);

  // The rows on show: one namespace or all, one role or all, the search on
  // name, node and detail.
  const rows = useMemo(() => {
    if (!namespaces) return [];
    const q = query.trim().toLowerCase();
    const out = [];
    for (const ns of namespaces) {
      if (picked && ns.name !== picked) continue;
      for (const o of ns.objects || []) {
        if (role && o.role !== role) continue;
        if (orphansOnly && !o.orphan) continue;
        if (
          q &&
          ![o.name, o.node, o.detail, o.kind].some((v) => (v || '').toLowerCase().includes(q))
        )
          continue;
        out.push({ ...o, namespace: o.namespace || ns.name });
      }
    }
    return out;
  }, [namespaces, picked, role, query, orphansOnly]);

  // What the rows on show weigh together, a namespace's own when it is the view.
  const totalSize = useMemo(() => rows.reduce((sum, o) => sum + (o.size || 0), 0), [rows]);

  const orphans = useMemo(() => {
    let n = 0;
    for (const ns of namespaces || []) {
      if (picked && ns.name !== picked) continue;
      n += (ns.objects || []).filter((o) => o.orphan).length;
    }
    return n;
  }, [namespaces, picked]);

  // The open object follows the table: closed when its row is gone, an
  // orphan only while its row says so.
  useEffect(() => {
    if (!namespaces) return;
    setSelected((cur) => {
      if (!cur) return cur;
      for (const ns of namespaces) {
        for (const o of ns.objects || []) {
          if ((o.namespace || ns.name) !== cur.namespace || o.kind !== cur.kind) continue;
          if (o.name !== cur.name) continue;
          return (o.orphan || '') === (cur.orphan || '') ? cur : { ...o, namespace: cur.namespace };
        }
      }
      return null;
    });
  }, [namespaces]);

  // The filter goes when the last orphan does, or the table would sit empty.
  useEffect(() => {
    if (orphans === 0) setOrphansOnly(false);
  }, [orphans]);

  const roles = useMemo(() => {
    if (!namespaces) return [];
    const counts = {};
    for (const ns of namespaces) {
      if (picked && ns.name !== picked) continue;
      for (const o of ns.objects || []) counts[o.role] = (counts[o.role] || 0) + 1;
    }
    return Object.keys(counts)
      .sort((a, b) => {
        const ia = ROLE_ORDER.indexOf(a);
        const ib = ROLE_ORDER.indexOf(b);
        return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib);
      })
      .map((r) => ({ role: r, count: counts[r] }));
  }, [namespaces, picked]);

  const total = useMemo(
    () => (namespaces || []).reduce((n, ns) => n + (ns.objects || []).length, 0),
    [namespaces]
  );

  const copyYaml = async () => {
    if (!detail?.yaml) return;
    if (!(await copyToClipboard(detail.yaml))) return;
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  // The backend judges the object again, so a row gone stale is refused
  // there and said here.
  const deleteOrphan = async () => {
    const o = deleting;
    setDeleteBusy(true);
    setDeleteError('');
    try {
      const res = await fetch(
        `${API_BASE_URL}/state/${encodeURIComponent(o.namespace)}/${o.kind.toLowerCase()}/${encodeURIComponent(o.name)}`,
        { method: 'DELETE' }
      );
      const data = await res.json().catch(() => null);
      if (!res.ok) throw new Error(data?.error || `Error ${res.status}`);
      setSelected(null);
    } catch (e) {
      setDeleteError(e.message || 'Could not delete the object');
    } finally {
      setDeleteBusy(false);
      setDeleting(null);
      load();
    }
  };

  const title = namespace ? `State of ${namespace}` : 'Cluster state';

  return (
    <div className="state-root">
      {namespace ? (
        <div className="navbar-container">
          <div className="navbar-left">
            <BrandMark />
            {namespace && (
              <button
                className="navbar-button"
                onClick={() => navigate(`/${namespace}`)}
                title="Back to the topology of this namespace"
              >
                <TopologyIcon className="app-icon" aria-hidden="true" />
                Topology
              </button>
            )}
          </div>
          <div
            className="navbar-center navbar-center-static"
            title="Every Kubernetes object KubeNDT creates or uses"
          >
            <ClusterIcon className="navbar-ns-icon" aria-hidden="true" />
            <div className="navbar-center-text">
              <span className="navbar-namespace">{title}</span>
            </div>
          </div>
          <div className="navbar-right">
            {namespace && auth.isAdmin && (
              <button
                className="navbar-button"
                onClick={() => navigate('/state')}
                title="The same view over every namespace"
              >
                <ClusterIcon className="app-icon" aria-hidden="true" />
                Whole cluster
              </button>
            )}
            <button className="navbar-button" onClick={load} title="Read the cluster again">
              <RefreshIcon className="app-icon" aria-hidden="true" />
              Refresh
            </button>
          </div>
        </div>
      ) : (
        <AppHeader
          title={{
            icon: ClusterIcon,
            label: title,
            hint: 'Every Kubernetes object KubeNDT creates or uses',
          }}
          current="state"
          actions={
            <button
              type="button"
              className="app-header-btn"
              onClick={load}
              title="Read the cluster again"
            >
              <RefreshIcon className="app-icon" aria-hidden="true" />
              Refresh
            </button>
          }
        />
      )}

      <div className="state-page">
        <aside className="state-list">
          {!namespace && (
            <div className="state-group">
              <div className="state-group-title">Namespaces</div>
              <button
                type="button"
                className={`state-item${picked === '' ? ' active' : ''}`}
                onClick={() => setPicked('')}
              >
                <span className="state-item-name">All</span>
                <span className="state-count">{total}</span>
              </button>
              {(namespaces || []).map((ns) => (
                <button
                  key={ns.name}
                  type="button"
                  className={`state-item${picked === ns.name ? ' active' : ''}`}
                  onClick={() => setPicked(ns.name)}
                  title={ns.role === 'system' ? "The platform's own namespace" : 'A lab'}
                >
                  <span className="state-item-name">{ns.name}</span>
                  {ns.role === 'system' && <span className="state-tag">system</span>}
                  <span className="state-count">{(ns.objects || []).length}</span>
                </button>
              ))}
            </div>
          )}
          <div className="state-group">
            <div className="state-group-title">What they are</div>
            <button
              type="button"
              className={`state-item${role === '' ? ' active' : ''}`}
              onClick={() => setRole('')}
            >
              <span className="state-item-name">Everything</span>
            </button>
            {roles.map((r) => (
              <button
                key={r.role}
                type="button"
                className={`state-item${role === r.role ? ' active' : ''}`}
                onClick={() => setRole(role === r.role ? '' : r.role)}
              >
                <span className="state-item-name">{roleLabel(r.role)}</span>
                <span className="state-count">{r.count}</span>
              </button>
            ))}
            {orphans > 0 && (
              <button
                type="button"
                className={`state-item${orphansOnly ? ' active' : ''}`}
                onClick={() => setOrphansOnly((v) => !v)}
                title="What no lab uses any more: objects of pods that are gone, expired locks, layouts kept for deleted namespaces"
              >
                <span className="state-item-name">Orphans</span>
                <span className="state-count">{orphans}</span>
              </button>
            )}
          </div>
        </aside>

        <main className="state-main">
          <div className="state-toolbar">
            <input
              type="search"
              className="state-search"
              placeholder="Filter by name, node or detail"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              aria-label="Filter the objects"
            />
            <span className="state-toolbar-count">
              {namespaces === null
                ? 'Loading…'
                : `${rows.length} object${rows.length === 1 ? '' : 's'}`}
              {namespaces !== null && rows.length > 0 && (
                <span
                  className="state-toolbar-size"
                  title="What the objects on show weigh together"
                >
                  {formatSize(totalSize)}
                </span>
              )}
            </span>
          </div>
          {error && <p className="state-note state-error">{error}</p>}
          {namespaces && namespaces.length === 0 && !error && (
            <p className="state-note">No namespace of KubeNDT in this cluster.</p>
          )}
          {rows.length > 0 && (
            <table className="state-table">
              <thead>
                <tr>
                  <th>Kind</th>
                  <th>Name</th>
                  {!namespace && !picked && <th>Namespace</th>}
                  <th>For KubeNDT</th>
                  <th>Node</th>
                  <th>Detail</th>
                  <th className="state-num">Size</th>
                  <th className="state-num">Age</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((o) => {
                  const key = `${o.namespace}/${o.kind}/${o.name}`;
                  const active =
                    selected &&
                    selected.namespace === o.namespace &&
                    selected.kind === o.kind &&
                    selected.name === o.name;
                  return (
                    <tr
                      key={key}
                      className={`state-row${active ? ' active' : ''}`}
                      onClick={() => {
                        setDeleteError('');
                        setSelected(active ? null : o);
                      }}
                      title={`resourceVersion ${o.resource_version}`}
                    >
                      <td className="state-kind">{o.kind}</td>
                      <td className="state-name">{o.name}</td>
                      {!namespace && !picked && <td className="state-muted">{o.namespace}</td>}
                      <td>
                        <span className={`state-tag state-tag-${o.role}`}>{roleLabel(o.role)}</span>
                        {o.orphan && (
                          <span className="state-tag state-tag-orphan" title={o.orphan}>
                            orphan
                          </span>
                        )}
                      </td>
                      <td className="state-muted">{o.node || ''}</td>
                      <td className="state-detail-cell">{o.detail || ''}</td>
                      <td className="state-num state-muted">{formatSize(o.size)}</td>
                      <td className="state-num state-muted">{formatAge(o.created_at)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </main>

        {selected && (
          <section className="state-detail" aria-label="Object">
            <header className="state-detail-head">
              <div className="state-detail-title">
                <span className="state-kind">{selected.kind}</span>
                <strong>{selected.name}</strong>
                <span className="state-muted">{selected.namespace}</span>
              </div>
              <div className="state-detail-actions">
                {selected.orphan && mayDelete && (
                  <button
                    type="button"
                    className="state-detail-btn state-detail-delete"
                    onClick={() => setDeleting(selected)}
                    title="Delete this orphan from the cluster"
                  >
                    <TrashIcon className="app-icon" aria-hidden="true" />
                    Delete
                  </button>
                )}
                <button
                  type="button"
                  className="state-detail-btn"
                  onClick={copyYaml}
                  disabled={!detail?.yaml}
                  title="Copy the YAML"
                >
                  <CopyIcon className="app-icon" aria-hidden="true" />
                  {copied ? 'Copied' : 'Copy'}
                </button>
                <button
                  type="button"
                  className="state-detail-btn"
                  onClick={() => setSelected(null)}
                  title="Close"
                >
                  <CloseIcon className="app-icon" aria-hidden="true" />
                </button>
              </div>
            </header>
            {selected.labels && Object.keys(selected.labels).length > 0 && (
              <div className="state-labels">
                {Object.entries(selected.labels).map(([k, v]) => (
                  <code key={k}>
                    {k}={v}
                  </code>
                ))}
              </div>
            )}
            {selected.orphan && (
              <p className="state-note state-orphan-note">
                Orphan: {selected.orphan}.{mayDelete ? '' : ' The owner account can delete it.'}
              </p>
            )}
            {deleteError && <p className="state-note state-error">{deleteError}</p>}
            {detailError && <p className="state-note state-error">{detailError}</p>}
            {!detail && !detailError && <p className="state-note">Loading…</p>}
            {detail?.yaml && <pre className="state-yaml">{detail.yaml}</pre>}
          </section>
        )}
      </div>

      <AlertModal
        isOpen={!!deleting}
        type="warning"
        danger
        title="Delete orphan"
        message={
          deleting && (
            <>
              Delete the {deleting.kind} <strong>'{deleting.name}'</strong> of {deleting.namespace}?
              <br />
              It is an orphan: {deleting.orphan}.
            </>
          )
        }
        confirmText="Delete"
        cancelText="Cancel"
        loading={deleteBusy}
        loadingText="Deleting…"
        onConfirm={deleteOrphan}
        onCancel={() => setDeleting(null)}
      />
    </div>
  );
};

// One view per address. The whole cluster's and each namespace's are the same
// component, and React Router would keep its state from one to the next: a
// namespace picked in the cluster's list, a role, a search, which then
// filtered another namespace down to nothing.
const StatePage = () => {
  const { namespace } = useParams();
  return <StateView key={namespace || ''} namespace={namespace} />;
};

export default StatePage;
