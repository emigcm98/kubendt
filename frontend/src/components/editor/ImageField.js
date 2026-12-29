import React, { useCallback, useState } from 'react';
import { imageNote } from '../podpanel/images';
import { ReactComponent as EditIcon } from '../../assets/images/icons/edit.svg';
import { ReactComponent as LockIcon } from '../../assets/images/icons/lock.svg';
import { ReactComponent as WarningIcon } from '../../assets/images/icons/warning.svg';
import ImagePicker, { sourceOf } from './ImagePicker';

// The image of a node and where it comes from. Pressed, it opens where another
// is chosen.
const ImageField = ({ node, driver, drivers, images, namespace, onCommit }) => {
  const [open, setOpen] = useState(false);
  const close = useCallback(() => setOpen(false), []);
  const image = node.image || '';
  const source = sourceOf(image, images);
  const note = imageNote(image, driver, drivers);
  return (
    <div>
      <span className="dlg-label">Image</span>
      <button
        type="button"
        className="dlg-input editor-image"
        title={image || 'Pick an image'}
        aria-label={`Image: ${image || 'none'}`}
        onClick={() => setOpen(true)}
      >
        <span>
          {source.private ? image.slice(image.lastIndexOf('/') + 1) : image || 'Pick one'}
        </span>
        <EditIcon className="app-icon" aria-hidden="true" />
      </button>
      {source.text && (
        <p className="dlg-hint editor-image-from">
          {source.private && <LockIcon className="app-icon" aria-hidden="true" />}
          {source.private ? `Private registry ${source.text}` : source.text}
        </p>
      )}
      {note && (
        <p className="dlg-hint editor-warn">
          <WarningIcon className="app-icon" aria-hidden="true" />
          {note}
        </p>
      )}
      {open && (
        <ImagePicker
          node={node}
          driver={driver}
          drivers={drivers}
          images={images}
          namespace={namespace}
          onPick={onCommit}
          onClose={close}
        />
      )}
    </div>
  );
};

export default ImageField;
