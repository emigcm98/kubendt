import React from 'react';
import { Handle } from 'reactflow';
import internetIcon from '../assets/images/nodes/internet.svg';
import { dotPlace, iconName, iconOf, labelDrop } from './nodeIcons';
import './CustomNode.css';

export const NODE_SIZE = 64;

// What the recovery of a pod's configuration is up to, for a tooltip.
export const recoveryNote = (pod) =>
  pod?.recovery === 'failed'
    ? `Its configuration could not be put back${pod.recoveryError ? `: ${pod.recoveryError}` : ''}. Restart it to try again.`
    : pod?.recovery === 'recovering'
      ? 'Its configuration is being put back'
      : '';

// bare is the drawing alone, for one that is not on the graph yet.
const CustomNode = ({ data, bare = false }) => {
  const icon = iconOf(data);
  const dot = dotPlace(icon, NODE_SIZE);

  // A pod that runs without all its configuration is not fine: the dot says so.
  const recovery = data.fullInfo?.recovery;
  return (
    <div
      className={`custom-node${data.selected ? ' node-selected' : ''}${data.deleting ? ' node-deleting' : ''}${data.creating ? ' node-creating' : ''}${data.restarting ? ' node-restarting' : ''}${data.restartSuccess ? ' node-restart-success' : ''}`}
      style={{ width: NODE_SIZE, height: NODE_SIZE, position: 'relative' }}
      title={data.tip}
    >
      <div
        className="label"
        style={{
          fontSize: NODE_SIZE * 0.13,
          padding: `${NODE_SIZE * 0.03}px ${NODE_SIZE * 0.06}px`,
          transform: `translate(-50%, ${labelDrop(icon) * 100}%)`,
        }}
      >
        {data.label}
      </div>

      <img src={icon.src} alt={iconName(data)} className="node-icon" />
      {/* In the editor a node the lab has already shows none. */}
      {data.type !== 'external' && !(data.draft && data.running) && (
        <div
          className={`status-dot ${
            data.draft
              ? 'status-off'
              : recovery === 'failed'
                ? 'status-error'
                : recovery === 'recovering'
                  ? 'status-notready'
                  : data.status === 'Running'
                    ? 'status-running'
                    : data.status === 'Pending'
                      ? 'status-pending'
                      : data.status === 'running-not-ready' || data.status === 'container-not-ready'
                        ? 'status-notready'
                        : 'status-error'
          }`}
          title={
            data.draft
              ? 'Not deployed yet'
              : recoveryNote(data.fullInfo) || data.status || 'unknown'
          }
          style={{
            width: `${NODE_SIZE / 6}px`,
            height: `${NODE_SIZE / 6}px`,
            bottom: `${dot.bottom}px`,
            right: `${dot.right}px`,
          }}
        />
      )}

      {/* Icono de internet si aplica */}
      {data.internet && (
        <img
          src={internetIcon}
          alt="internet"
          title={`Internet gateway: NAT in ${data.internet}`}
          style={{
            position: 'absolute',
            width: `${NODE_SIZE / 3}px`,
            height: `${NODE_SIZE / 3}px`,
            top: '0px',
            right: '0px',
            zIndex: 50,
          }}
        />
      )}

      {/* Restart spinner */}
      {data.restarting && (
        <div
          className="restart-spinner"
          title="Restarting..."
          style={{
            width: `${NODE_SIZE / 6}px`,
            height: `${NODE_SIZE / 6}px`,
            top: `${-NODE_SIZE / 18}px`,
            right: `${-NODE_SIZE / 18}px`,
          }}
        />
      )}

      {/* Invisible center handles */}
      {!bare &&
        ['source', 'target'].map((type) => (
          <Handle
            key={type}
            id="center"
            type={type}
            style={{
              top: NODE_SIZE / 2 - 2,
              left: NODE_SIZE / 2 - 2,
              width: 4,
              height: 4,
              background: 'transparent',
              border: 'none',
              position: 'absolute',
              pointerEvents: 'none',
            }}
          />
        ))}
    </div>
  );
};

export default CustomNode;
