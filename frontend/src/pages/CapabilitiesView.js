import React, { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { iconOf } from '../components/nodeIcons';
import Tooltip from '../components/Tooltip';
import { sampleText, typeLabel } from './capabilityIndex';
import './CapabilitiesView.css';

// A driver is drawn as its nodes are by default, by its type.
export const typeIcon = (type) => iconOf({ type: type === 'controller' ? 'host' : type }).src;

export const driverPath = (name, capId) =>
  `/drivers/${encodeURIComponent(name)}${capId ? `#${capId}` : ''}`;
export const capabilityPath = (id) => `/drivers/capabilities/${encodeURIComponent(id)}`;

// A link the router follows, with an address of its own for a new tab.
export const Go = ({ to, children, onClick, ...rest }) => {
  const navigate = useNavigate();
  return (
    <a
      href={to}
      {...rest}
      onClick={(e) => {
        onClick?.(e);
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        navigate(to);
      }}
    >
      {children}
    </a>
  );
};

// The left column of the capabilities view: the matrix, then each capability.
export const CapabilityList = ({ groups, selected }) => {
  const navigate = useNavigate();
  const list = useRef(null);
  // The list is longer than the window: keep the one picked in sight.
  useEffect(() => {
    const active = list.current?.querySelector('.drivers-item.active');
    if (active?.scrollIntoView) active.scrollIntoView({ block: 'nearest' });
  }, [selected]);
  return (
    <div ref={list}>
      <div className="drivers-group">
        <button
          type="button"
          className={`drivers-item${selected ? '' : ' active'}`}
          onClick={() => navigate('/drivers/capabilities')}
        >
          <span className="drivers-item-name">All capabilities</span>
        </button>
      </div>
      {groups.map((g) => (
        <div className="drivers-group" key={g.key}>
          <div className="drivers-group-title">{g.title}</div>
          {g.capabilities.map((cap) => (
            <button
              key={cap.id}
              type="button"
              className={`drivers-item${selected === cap.id ? ' active' : ''}`}
              onClick={() => navigate(capabilityPath(cap.id))}
            >
              <span className="drivers-item-name">{cap.label}</span>
            </button>
          ))}
        </div>
      ))}
    </div>
  );
};

// Who does what at a glance: a row per capability, a column per driver.
export const CapabilityMatrix = ({ groups, driverGroups }) => {
  const drivers = driverGroups.flatMap((g) => g.drivers);
  const firstOfType = new Set(driverGroups.map((g) => g.drivers[0]?.name));
  // The names read upwards, so the column under the pointer is marked up to its name.
  const [over, setOver] = useState(null);
  const track = (e) => setOver(e.target.closest('[data-driver]')?.dataset.driver || null);
  const column = (name) =>
    `${firstOfType.has(name) ? ' caps-matrix-edge' : ''}${over === name ? ' caps-matrix-over' : ''}`;
  return (
    <>
      <header className="drivers-head">
        <div>
          <h1 className="drivers-head-name">Capabilities</h1>
          <div className="drivers-head-sub">
            What the nodes of each driver can do. A row opens the capability, a column its driver.
          </div>
        </div>
      </header>
      <div className="caps-matrix-scroll">
        <table
          className="caps-matrix"
          onMouseOver={track}
          onFocus={track}
          onMouseLeave={() => setOver(null)}
          onBlur={() => setOver(null)}
        >
          <thead>
            <tr>
              <th rowSpan="2" className="caps-matrix-corner" aria-label="Capability" />
              <th rowSpan="2" className="caps-matrix-count-head">
                Actions
              </th>
              {driverGroups.map((g) => (
                <th
                  key={g.type}
                  colSpan={g.drivers.length}
                  className="caps-matrix-type caps-matrix-edge"
                >
                  {typeLabel(g.type)}
                </th>
              ))}
            </tr>
            <tr>
              {drivers.map((d) => (
                <th
                  key={d.name}
                  scope="col"
                  data-driver={d.name}
                  className={`caps-matrix-driver${column(d.name)}`}
                >
                  <Go to={driverPath(d.name)}>{d.name}</Go>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => (
              <React.Fragment key={g.key}>
                <tr className="caps-matrix-group">
                  <th colSpan={drivers.length + 2}>{g.title}</th>
                </tr>
                {g.capabilities.map((cap) => {
                  const has = new Set(cap.drivers.map((d) => d.name));
                  return (
                    <tr key={cap.id}>
                      <th scope="row" className="caps-matrix-cap">
                        <Go to={capabilityPath(cap.id)}>{cap.label}</Go>
                      </th>
                      <td className="caps-matrix-count">{cap.actions.length}</td>
                      {cap.universal ? (
                        <td colSpan={drivers.length} className="caps-matrix-every caps-matrix-edge">
                          every node
                        </td>
                      ) : (
                        drivers.map((d) => (
                          <td
                            key={d.name}
                            data-driver={d.name}
                            className={`caps-matrix-cell${column(d.name)}`}
                          >
                            {has.has(d.name) && (
                              <Tooltip text={`${cap.label} on ${d.name}`} position="top" delay={80}>
                                <Go
                                  to={driverPath(d.name, cap.id)}
                                  aria-label={`${cap.label} on ${d.name}`}
                                >
                                  <span className="caps-matrix-mark" />
                                </Go>
                              </Tooltip>
                            )}
                          </td>
                        ))
                      )}
                    </tr>
                  );
                })}
              </React.Fragment>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
};

const DriverLinks = ({ names, capId }) =>
  names.map((name) => (
    <Go key={name} to={driverPath(name, capId)} className="caps-driver">
      {name}
    </Go>
  ));

// One action of a capability: its parameters once, then what each driver
// runs for the sample, drivers with the same commands in one block.
const ActionCard = ({ action, capability, showCommands }) => (
  <article className="caps-action" id={action.name}>
    <div className="caps-action-head">
      <code className="caps-action-name">{action.name}</code>
      <span className="caps-action-label">{action.label}</span>
      {action.drivers.length < capability.drivers.length && (
        <span className="caps-bare caps-action-only">
          only on <DriverLinks names={action.drivers} capId={capability.id} />
        </span>
      )}
    </div>
    <div className="caps-action-params">
      {action.params.length > 0 ? (
        action.params.map((p) => (
          <span key={p.name} className="drivers-param">
            <code>{p.name}</code>{' '}
            <em>
              {p.type}
              {p.required === false ? ', optional' : ''}
            </em>
          </span>
        ))
      ) : (
        <span className="drivers-muted">no parameters</span>
      )}
    </div>
    {showCommands && (action.blocks.length > 0 || action.bare.length > 0) && (
      <>
        {action.blocks.length > 0 && Object.keys(action.sample || {}).length > 0 && (
          <div className="drivers-example-params">with {sampleText(action.sample)}</div>
        )}
        {action.blocks.length > 0 && (
          <div className="caps-blocks">
            {action.blocks.map((b) => (
              <div className="caps-block" key={b.key}>
                {capability.drivers.length > 1 && !capability.universal && (
                  <div className="caps-block-drivers">
                    <DriverLinks names={b.drivers} capId={capability.id} />
                  </div>
                )}
                {b.ownSample && (
                  <div className="drivers-example-params">with {sampleText(b.params)}</div>
                )}
                {b.commands.map((c, i) => (
                  <code key={i} className="drivers-example-cmd">
                    {c}
                  </code>
                ))}
              </div>
            ))}
          </div>
        )}
        {!capability.universal && action.bare.length > 0 && (
          <div
            className="caps-bare"
            title="Planned on the node itself or from a file, so there is nothing to show for sample parameters"
          >
            No sample commands for <DriverLinks names={action.bare} capId={capability.id} />
          </div>
        )}
      </>
    )}
  </article>
);

// One capability: who implements it, its actions compared across drivers
// and its reads.
export const CapabilityDetail = ({ capability: cap }) => {
  const [showCommands, setShowCommands] = useState(true);
  const types = [...new Set(cap.drivers.map((d) => d.type))];
  const hasCommands = cap.actions.some((a) => a.blocks.length > 0);
  return (
    <div className="caps-detail">
      <header className="drivers-head">
        <div>
          <h1 className="drivers-head-name">{cap.label}</h1>
          <div className="drivers-head-sub">
            <code className="drivers-cap-id">{cap.id}</code>
            {cap.universal && <span className="drivers-tag">on every node</span>}
          </div>
        </div>
      </header>
      {cap.description && <p className="caps-desc">{cap.description}</p>}

      <dl className="drivers-facts">
        {cap.universal ? (
          <>
            <dt>Drivers</dt>
            <dd>Run by the platform outside the driver, on any pod.</dd>
          </>
        ) : (
          types.map((type) => (
            <React.Fragment key={type}>
              <dt>{typeLabel(type)}</dt>
              <dd className="caps-chips">
                {cap.drivers
                  .filter((d) => d.type === type)
                  .map((d) => (
                    <Go key={d.name} to={driverPath(d.name, cap.id)} className="caps-chip">
                      <img src={typeIcon(d.type)} alt="" className="caps-chip-icon" />
                      {d.name}
                    </Go>
                  ))}
              </dd>
            </React.Fragment>
          ))
        )}
      </dl>

      {cap.actions.length > 0 && (
        <section className="caps-section">
          <h2 className="drivers-section-title">
            Actions <span className="drivers-count">{cap.actions.length}</span>
            {hasCommands && (
              <button
                type="button"
                className="drivers-cap-toggle"
                onClick={() => setShowCommands((v) => !v)}
                title="The commands each driver runs, for sample parameters"
              >
                {showCommands ? 'Hide commands' : 'Show commands'}
              </button>
            )}
          </h2>
          {cap.actions.map((a) => (
            <ActionCard key={a.name} action={a} capability={cap} showCommands={showCommands} />
          ))}
        </section>
      )}

      {cap.reads.length > 0 && (
        <section className="caps-section">
          <h2 className="drivers-section-title">
            Reads <span className="drivers-count">{cap.reads.length}</span>
          </h2>
          <table className="drivers-table caps-reads">
            <thead>
              <tr>
                <th>Read</th>
                <th>Columns</th>
                <th>Drivers</th>
              </tr>
            </thead>
            <tbody>
              {cap.reads.map((r) => (
                <tr key={r.id}>
                  <td>{r.label}</td>
                  <td className="drivers-muted">{r.columns.map((c) => c.label).join(', ')}</td>
                  <td>
                    {r.drivers.length === cap.drivers.length ? (
                      <span className="drivers-muted">all of them</span>
                    ) : (
                      <span className="caps-block-drivers">
                        <DriverLinks names={r.drivers} capId={cap.id} />
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
    </div>
  );
};
