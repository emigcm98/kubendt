import React from 'react';
import { BaseEdge } from 'reactflow';
import { linkPoints, pathOf } from './linkKinds';

// A cable between two node centers. data.offset moves it sideways, so several
// links between the same two nodes sit next to each other instead of on top
// of one another. data.stroke is how its kind is drawn.
const LinkEdge = ({
  sourceX,
  sourceY,
  targetX,
  targetY,
  data,
  style,
  markerEnd,
  interactionWidth,
}) => {
  const offset = data?.offset || 0;
  const dx = targetX - sourceX;
  const dy = targetY - sourceY;
  const len = Math.hypot(dx, dy) || 1;
  const ox = (-dy / len) * offset;
  const oy = (dx / len) * offset;
  const path = pathOf(
    linkPoints(
      { x: sourceX + ox, y: sourceY + oy },
      { x: targetX + ox, y: targetY + oy },
      data?.stroke,
      !!data?.linkName
    )
  );
  return (
    <BaseEdge path={path} style={style} markerEnd={markerEnd} interactionWidth={interactionWidth} />
  );
};

export default LinkEdge;
