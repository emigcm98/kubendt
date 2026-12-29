// Mirrors helpers/images.go in the backend: a reference split into its name
// and its version, a tag or a digest, so `alpine:3.24.2` and
// `docker.io/library/alpine:3.24.2` meet and a missing tag reads as latest.
export const imageRef = (ref) => {
  let name = String(ref || '').trim();
  let version = ':latest';
  const at = name.indexOf('@');
  if (at >= 0) {
    version = `@${name.slice(at + 1)}`;
    name = name.slice(0, at);
  } else {
    const colon = name.lastIndexOf(':');
    if (colon > name.lastIndexOf('/')) {
      version = `:${name.slice(colon + 1)}`;
      name = name.slice(0, colon);
    }
  }
  const slash = name.indexOf('/');
  const first = slash < 0 ? name : name.slice(0, slash);
  const rest = slash < 0 ? '' : name.slice(slash + 1);
  if (slash < 0) name = `docker.io/library/${name}`;
  else if (first === 'docker.io' && !rest.includes('/')) name = `docker.io/library/${rest}`;
  else if (!/[.:]/.test(first) && first !== 'localhost') name = `docker.io/${name}`;
  return { name, version };
};

const lastName = (name) => name.slice(name.lastIndexOf('/') + 1);

// Whether image is one of the known references: the same name and tag, or
// the same digest. A tag never matches a digest. One known as localhost/ is
// built on each site and kept where it likes, so only its last name counts.
export const imageKnown = (known, image) => {
  const { name, version } = imageRef(image);
  return (known || []).some((k) => {
    const r = imageRef(k);
    if (r.version !== version) return false;
    return (
      r.name === name || (r.name.startsWith('localhost/') && lastName(r.name) === lastName(name))
    );
  });
};

const lastOf = (image) => image.slice(image.lastIndexOf('/') + 1);
export const nameOf = (image) =>
  image.slice(0, image.length - lastOf(image).replace(/^[^:@]*/, '').length);
const versionOf = (image) => image.slice(nameOf(image).length + 1);

// Which driver an image is for, or why a node of it deploys with a warning.
export const coverage = ({ image, drivers, tried }) => {
  if (drivers.length > 0) return { known: true, text: drivers.join(', ') };
  const byVersion = {};
  tried.forEach((t) => {
    // The same version under another name is another image.
    const version = versionOf(t.image) === versionOf(image) ? t.image : versionOf(t.image);
    byVersion[version] = [...(byVersion[version] || []), t.driver];
  });
  const said = Object.entries(byVersion).map(
    ([version, names]) =>
      `${names.join(', ')} ${names.length > 1 ? 'were' : 'was'} tried with ${version}`
  );
  if (said.length > 0) return { known: false, text: said.join(', ') };
  return { known: false, text: 'No driver was tried with it' };
};

// What the drivers know of an image: the ones it is of, and the ones tried with
// another version of it.
export const imageEntry = (image, drivers) => {
  const { name } = imageRef(image);
  const own = (drivers || []).filter((d) => imageKnown(d.knownImages, image));
  return {
    image,
    drivers: own.map((d) => d.name),
    tried: own.length
      ? []
      : (drivers || []).flatMap((d) =>
          (d.knownImages || [])
            .filter((k) => lastName(imageRef(k).name) === lastName(name))
            .map((k) => ({ driver: d.name, image: k }))
        ),
  };
};

// Why a node of a driver would deploy with a warning on an image, '' when there
// is nothing to say: the image is the driver's, or the driver names none.
export const imageNote = (image, driver, drivers) => {
  if (!image || !driver?.knownImages?.length || imageKnown(driver.knownImages, image)) return '';
  const entry = imageEntry(image, drivers);
  if (entry.drivers.length) {
    return `It is an image of ${entry.drivers.join(', ')}. ${driver.name} was not tried with it.`;
  }
  return `${coverage(entry).text}. It may work.`;
};
