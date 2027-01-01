import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import AppHeader, { CATALOG } from '../components/AppHeader';
import { API_BASE_URL } from '../config';
import '../components/NamespaceNavbar.css';
import './DriversPage.css';
import { ReactComponent as BoxIcon } from '../assets/images/icons/box.svg';
import {
  capabilityIndex,
  groupCapabilities,
  groupDrivers,
  paramTakes,
  sampleText,
  typeLabel,
} from './capabilityIndex';
import {
  CapabilityDetail,
  CapabilityList,
  CapabilityMatrix,
  Go,
  capabilityPath,
  typeIcon,
} from './CapabilitiesView';

const TOOL_LABELS = { trace: 'Traceroute', iperf: 'Throughput test' };

// GET /drivers read two ways, for whoever writes a topology or an action:
// by driver, what its nodes can do, read and run, and by capability, who
// implements it and how.
const DriversPage = ({ view = 'drivers' }) => {
  const navigate = useNavigate();
  const { driver: wanted, capability: wantedCapability } = useParams();
  const [drivers, setDrivers] = useState(null);
  const [families, setFamilies] = useState([]);
  const [error, setError] = useState('');

  useEffect(() => {
    let stopped = false;
    (async () => {
      try {
        const res = await fetch(`${API_BASE_URL}/drivers/`);
        if (!res.ok) throw new Error(`Error ${res.status}`);
        const data = await res.json();
        if (stopped) return;
        setFamilies(Array.isArray(data.families) ? data.families : []);
        setDrivers(Array.isArray(data.drivers) ? data.drivers : []);
      } catch (e) {
        if (!stopped) {
          setError(e.message || 'Could not load the drivers');
          setDrivers([]);
        }
      }
    })();
    return () => {
      stopped = true;
    };
  }, []);

  const groups = useMemo(() => groupDrivers(drivers), [drivers]);
  const capabilities = useMemo(() => capabilityIndex(drivers), [drivers]);
  const capabilityGroups = useMemo(
    () => groupCapabilities(capabilities, families),
    [capabilities, families]
  );
  const byCapability = view === 'capabilities';

  const selected = useMemo(() => {
    if (byCapability || !drivers || drivers.length === 0) return null;
    if (wanted) return drivers.find((d) => d.name === wanted) || null;
    return groups[0]?.drivers[0] || drivers[0];
  }, [byCapability, drivers, groups, wanted]);

  const capability = useMemo(
    () => (byCapability && capabilities.find((c) => c.id === wantedCapability)) || null,
    [byCapability, capabilities, wantedCapability]
  );

  // Each page opens at its top, or at the card a link from the capabilities
  // side names.
  const pane = useRef(null);
  useEffect(() => {
    const id = decodeURIComponent(window.location.hash.slice(1));
    const card = selected && id ? document.getElementById(id) : null;
    if (card?.scrollIntoView) card.scrollIntoView();
    else if (pane.current) pane.current.scrollTop = 0;
  }, [selected, capability, byCapability]);

  const loaded = drivers && drivers.length > 0;
  return (
    <div className="drivers-root">
      <AppHeader
        title={{ icon: BoxIcon, label: CATALOG.label, hint: CATALOG.hint }}
        current="drivers"
      />

      <div className="drivers-page">
        <aside className="drivers-list">
          <div className="drivers-views" role="tablist" aria-label="Read the catalog by">
            <button
              type="button"
              role="tab"
              aria-selected={!byCapability}
              className={`drivers-view${byCapability ? '' : ' active'}`}
              onClick={() => navigate('/drivers')}
            >
              Drivers
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={byCapability}
              className={`drivers-view${byCapability ? ' active' : ''}`}
              onClick={() => navigate('/drivers/capabilities')}
            >
              Capabilities
            </button>
          </div>
          <div className="drivers-list-body">
            {drivers === null && <p className="drivers-note">Loading…</p>}
            {error && <p className="drivers-note drivers-error">{error}</p>}
            {byCapability && loaded && (
              <CapabilityList groups={capabilityGroups} selected={wantedCapability || ''} />
            )}
            {!byCapability &&
              groups.map((g) => (
                <div className="drivers-group" key={g.type}>
                  <div className="drivers-group-title">{typeLabel(g.type)}</div>
                  {g.drivers.map((d) => (
                    <button
                      key={d.name}
                      type="button"
                      className={`drivers-item${selected?.name === d.name ? ' active' : ''}`}
                      onClick={() => navigate(`/drivers/${d.name}`)}
                    >
                      <img src={typeIcon(d.type)} alt="" className="drivers-item-icon" />
                      <span className="drivers-item-name">{d.name}</span>
                      {d.isDefault && <span className="drivers-tag">default</span>}
                    </button>
                  ))}
                </div>
              ))}
          </div>
        </aside>
        <main className="drivers-detail" ref={pane}>
          {!byCapability && loaded && !selected && (
            <p className="drivers-note">
              No driver named <code>{wanted}</code>.
            </p>
          )}
          {selected && <DriverDetail driver={selected} families={families} />}
          {byCapability && loaded && wantedCapability && !capability && (
            <p className="drivers-note">
              No capability named <code>{wantedCapability}</code>.
            </p>
          )}
          {byCapability && loaded && !wantedCapability && (
            <CapabilityMatrix groups={capabilityGroups} driverGroups={groups} />
          )}
          {capability && <CapabilityDetail key={capability.id} capability={capability} />}
        </main>
      </div>
    </div>
  );
};

const DriverDetail = ({ driver, families }) => {
  const groups = groupCapabilities(driver.capabilities, families);
  const naming = driver.interfaceNameConstraints;
  return (
    <>
      <header className="drivers-head">
        <img src={typeIcon(driver.type)} alt="" className="drivers-head-icon" />
        <div>
          <h1 className="drivers-head-name">{driver.name}</h1>
          <div className="drivers-head-sub">
            <span>{driver.type}</span>
            {driver.isDefault && (
              <span className="drivers-tag">
                default for {typeLabel(driver.type).toLowerCase()}
              </span>
            )}
            {driver.aliases?.length > 0 && <span>also answers to {driver.aliases.join(', ')}</span>}
          </div>
        </div>
      </header>

      <dl className="drivers-facts">
        <dt>Executor</dt>
        <dd>
          <code>{driver.executor || 'kubectl'}</code>
        </dd>
        <dt>Interface naming</dt>
        <dd>
          {naming ? (
            <>
              <code>{naming.patternHuman || naming.pattern}</code>
              {naming.reserved?.length > 0 && (
                <>
                  {' '}
                  reserved <code>{naming.reserved.join(', ')}</code>
                </>
              )}
            </>
          ) : (
            'Linux default'
          )}
        </dd>
        <dt>Images tried</dt>
        <dd>
          {driver.knownImages?.length > 0 ? (
            driver.knownImages.map((img) => <code key={img}>{img}</code>)
          ) : (
            <span className="drivers-muted">any image</span>
          )}
        </dd>
        {driver.imageSource && (
          <>
            <dt>Built on site</dt>
            <dd>
              From <code>{driver.imageSource.built}</code>, no registry carries it.
              {driver.imageSource.terms && ` ${driver.imageSource.terms}`}
            </dd>
          </>
        )}
        <dt>Tools</dt>
        <dd>
          {driver.tools?.length > 0 ? (
            driver.tools.map((t) => TOOL_LABELS[t] || t).join(', ')
          ) : (
            <span className="drivers-muted">none</span>
          )}
        </dd>
        <dt>Shells</dt>
        <dd>
          {driver.shells?.length > 0 ? (
            driver.shells.map((s) => s.label).join(', ')
          ) : (
            <span className="drivers-muted">none</span>
          )}
        </dd>
      </dl>

      {groups.map((g) => {
        // What the platform runs on any pod is not the driver's to count.
        const universal = g.capabilities.every((c) => c.universal);
        return (
          <section className="drivers-caps" key={g.key}>
            <h2 className="drivers-section-title">
              {g.title}
              {!universal && <span className="drivers-count">{g.capabilities.length}</span>}
            </h2>
            {universal && (
              <p className="drivers-section-note">
                Run by the platform outside the driver, on any pod.
              </p>
            )}
            {g.capabilities.map((cap) => (
              <CapabilityCard key={cap.id} cap={cap} />
            ))}
          </section>
        );
      })}
    </>
  );
};

// A capability: its actions with their parameters and, unfolded, the
// commands the driver runs for the sample parameters of each.
const CapabilityCard = ({ cap }) => {
  const [showCommands, setShowCommands] = useState(false);
  const hasExamples = (cap.methods || []).some((m) => m.example);
  return (
    <article className="drivers-cap" id={cap.id}>
      <div className="drivers-cap-head">
        <h3 className="drivers-cap-title">
          <Go to={capabilityPath(cap.id)} title="Every driver that implements it, compared">
            {cap.label || cap.id}
          </Go>
        </h3>
        <code className="drivers-cap-id">{cap.id}</code>
        {hasExamples && (
          <button
            type="button"
            className="drivers-cap-toggle"
            onClick={() => setShowCommands((v) => !v)}
            title="The commands the driver runs, for sample parameters"
          >
            {showCommands ? 'Hide commands' : 'Show commands'}
          </button>
        )}
      </div>
      {cap.description && <p className="drivers-cap-desc">{cap.description}</p>}
      {cap.methods?.length > 0 && (
        <table className="drivers-table">
          <thead>
            <tr>
              <th>Action</th>
              <th>What it does</th>
              <th>Parameters</th>
            </tr>
          </thead>
          <tbody>
            {cap.methods.map((m) => (
              <React.Fragment key={m.name}>
                <tr>
                  <td>
                    <code>{m.name}</code>
                  </td>
                  <td>
                    {m.label}
                    {m.undo && (
                      <span className="drivers-undo">
                        undone by <code>{m.undo}</code>
                      </span>
                    )}
                  </td>
                  <td>
                    {m.params?.length > 0 ? (
                      m.params.map((p) => (
                        <span key={p.name} className="drivers-param">
                          <code>{p.name}</code> <em>{paramTakes(p)}</em>
                        </span>
                      ))
                    ) : (
                      <span className="drivers-muted">none</span>
                    )}
                  </td>
                </tr>
                {showCommands && m.example && (
                  <tr className="drivers-example-row">
                    <td colSpan="3">
                      <div className="drivers-example">
                        {Object.keys(m.example.params || {}).length > 0 && (
                          <span className="drivers-example-params">
                            with {sampleText(m.example.params)}
                          </span>
                        )}
                        {(m.example.commands || []).map((c, i) => (
                          <code key={i} className="drivers-example-cmd">
                            {c}
                          </code>
                        ))}
                      </div>
                    </td>
                  </tr>
                )}
              </React.Fragment>
            ))}
          </tbody>
        </table>
      )}
      {cap.inspections?.length > 0 && (
        <div className="drivers-inspections">
          <span className="drivers-inspections-label">Reads</span>
          {cap.inspections.map((i) => (
            <span
              key={i.id}
              className="drivers-inspection"
              title={(i.columns || []).map((c) => c.label).join(', ')}
            >
              {i.label}
            </span>
          ))}
        </div>
      )}
    </article>
  );
};

export default DriversPage;
