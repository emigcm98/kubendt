import React from 'react';
import { ReactComponent as CursorIcon } from '../assets/images/icons/cursor.svg';
import { ReactComponent as TrashIcon } from '../assets/images/icons/trash.svg';
import { ReactComponent as NoteIcon } from '../assets/images/icons/note.svg';
import { ReactComponent as SquareIcon } from '../assets/images/icons/square.svg';
import { ReactComponent as CircleIcon } from '../assets/images/icons/circle.svg';
import { ReactComponent as LinkIcon } from '../assets/images/icons/link.svg';

// The tools, a row of their own beside the graph's controls. Select is
// the resting state. A drawing tool stays lit while it is picked, and
// drawing a shape, Esc or clicking it again goes back to select. The delete
// tool stays until Esc or a second click, to take several shapes in a row.
export const DRAW_TOOLS = [
  ['note', NoteIcon, 'Note: drag on the graph to place one'],
  ['rect', SquareIcon, 'Rectangle: drag on the graph to draw one'],
  ['ellipse', CircleIcon, 'Ellipse: drag on the graph to draw one'],
];
const TOOLS = [
  ['select', CursorIcon, 'Select and move'],
  ['delete', TrashIcon, 'Delete: click a shape to remove it'],
  ...DRAW_TOOLS,
];

// The link tool joins two pods of the lab, where the account may change it.
const LINK_TOOL = ['link', LinkIcon, 'Link: click two nodes to join them'];

const AnnotationToolbar = ({ tool, setTool, disabled = false, canLink = false }) => (
  <div className="graph-controls graph-tools">
    {(canLink ? [TOOLS[0], LINK_TOOL, ...TOOLS.slice(1)] : TOOLS).map(([id, Icon, title]) => (
      <button
        key={id}
        type="button"
        className={`graph-control-btn${tool === id ? ' graph-control-btn-active' : ''}`}
        title={title}
        disabled={disabled}
        onClick={() => setTool(tool === id ? 'select' : id)}
      >
        <Icon className="app-icon" aria-hidden="true" />
      </button>
    ))}
  </div>
);

export default AnnotationToolbar;
