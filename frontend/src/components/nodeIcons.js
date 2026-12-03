// The drawings a node may be shown with, under the names the backend's
// catalogue gives them (GET /network/node-icons). A tall drawing reaches the
// bottom of its box, so the node's label and its interfaces' labels sit
// further out; a raised dot sits on a flat drawing's front edge.
import serverIcon from '../assets/images/nodes/host.svg';
import desktopIcon from '../assets/images/nodes/desktop.svg';
import laptopIcon from '../assets/images/nodes/laptop.svg';
import printerIcon from '../assets/images/nodes/printer.svg';
import routerIcon from '../assets/images/nodes/router.svg';
import switchIcon from '../assets/images/nodes/switch.svg';
import l3SwitchIcon from '../assets/images/nodes/l3-switch.svg';
import hubIcon from '../assets/images/nodes/hub.svg';
import firewallIcon from '../assets/images/nodes/firewall.svg';
import databaseIcon from '../assets/images/nodes/database.svg';
import accessPointIcon from '../assets/images/nodes/access-point.svg';
import wirelessSegmentIcon from '../assets/images/nodes/wireless-segment.svg';
import gnbIcon from '../assets/images/nodes/gnb.svg';
import ueIcon from '../assets/images/nodes/ue.svg';
import unknownIcon from '../assets/images/nodes/unknown.svg';
import cloudIcon from '../assets/images/nodes/cloud.svg';

export const NODE_ICONS = {
  server: { src: serverIcon, tall: true },
  desktop: { src: desktopIcon, tall: true },
  laptop: { src: laptopIcon, tall: true },
  printer: { src: printerIcon, raised: true },
  router: { src: routerIcon },
  switch: { src: switchIcon, raised: true },
  'l3-switch': { src: l3SwitchIcon, tall: true },
  hub: { src: hubIcon, raised: true },
  firewall: { src: firewallIcon, tall: true },
  database: { src: databaseIcon, tall: true },
  'access-point': { src: accessPointIcon, tall: true },
  'wireless-segment': { src: wirelessSegmentIcon, raised: true },
  gnb: { src: gnbIcon, tall: true },
  ue: { src: ueIcon, tall: true },
  unknown: { src: unknownIcon, tall: true },
};

// The external network is no node of the lab: the cloud, always.
export const EXTERNAL_ICON = { src: cloudIcon };

const BY_TYPE = { host: 'server', router: 'router', switch: 'switch' };

// The name a node is drawn by: the icon it names, its type's otherwise. A
// name this frontend does not know, from a newer backend, is the unknown one.
export const iconName = (data) => {
  if (data?.type === 'external') return 'external';
  if (data?.icon) return NODE_ICONS[data.icon] ? data.icon : 'unknown';
  return BY_TYPE[data?.type] || 'server';
};

export const iconOf = (data) => {
  const name = iconName(data);
  return name === 'external' ? EXTERNAL_ICON : NODE_ICONS[name];
};

// Where the status dot sits, in px from the box's bottom right.
export const dotPlace = (icon, size) =>
  icon?.raised ? { bottom: size / 5, right: size / 8 } : { bottom: size / 7, right: size / 10 };

// How far under the icon its label hangs, in label heights.
export const labelDrop = (icon) => (icon?.tall ? 1.5 : 1);

// The radii the interface labels sit at around a node: a tall drawing is
// narrower and reaches lower, so they go further down and closer in.
export const labelRadii = (icon, size) => {
  const v = size * 0.54;
  const h = size * 0.72;
  const d = size * 0.12;
  return icon?.tall ? { v: v + d, h: h - d, s: 5 } : { v, h, s: 5 };
};

// The type of a node the request names by its driver alone, as the backend
// will give it; a host while the drivers are not known.
export const specType = (spec, driverTypes) => {
  if (spec?.type) return spec.type;
  const t = driverTypes?.[spec?.driver];
  return t === 'router' || t === 'switch' ? t : 'host';
};
