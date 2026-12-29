import { useCallback, useEffect, useState } from 'react';
import { API_BASE_URL } from '../../config';

const read = async (path) => {
  try {
    const res = await fetch(`${API_BASE_URL}${path}`);
    return res.ok ? await res.json() : null;
  } catch {
    return null;
  }
};

// Every file of the tree the file manager answers, by its whole path.
const pathsOf = (files) =>
  (files || []).flatMap((f) => (f.isDir ? pathsOf(f.children) : [f.path || f.name]));

// The plain one of each type first, then by name. The API gives them in no order.
const inOrder = (drivers) =>
  [...drivers].sort((a, b) => !!b.isDefault - !!a.isDefault || a.name.localeCompare(b.name));

// What the editor offers: the drivers, the kinds of link, the icons, the
// images of the private registries this namespace may use and its files. What
// cannot be read is offered empty, and typed by hand.
export const useCatalogue = (namespace) => {
  const [catalogue, setCatalogue] = useState({
    loaded: false,
    drivers: [],
    kinds: [],
    kindsTaken: false,
    icons: null,
    images: [],
    files: [],
  });
  const put = (part) => setCatalogue((was) => ({ ...was, ...part }));

  const readFiles = useCallback(async () => {
    const data = await read(`/files/${namespace}`);
    if (data) put({ files: pathsOf(data.files).sort() });
  }, [namespace]);

  useEffect(() => {
    let gone = false;
    const then = (path, part) =>
      read(path).then((data) => {
        if (!gone) put(part(data));
      });
    then('/drivers/', (d) => ({
      loaded: true,
      drivers: Array.isArray(d?.drivers) ? inOrder(d.drivers) : [],
    }));
    then('/network/link-kinds', (d) => ({ kinds: d?.kinds || [], kindsTaken: !!d?.supported }));
    then('/network/node-icons', (d) => ({ icons: d }));
    then(`/network/images/${namespace}`, (d) => ({ images: d?.images || [] }));
    readFiles();
    return () => {
      gone = true;
    };
  }, [namespace, readFiles]);

  return { ...catalogue, readFiles };
};
