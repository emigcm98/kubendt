import { pushIn } from './AnnotationStyleBar';

test('a bar by the edge of the graph is pushed in, whole', () => {
  expect(pushIn(500, 200, 1000)).toBe(0);
  expect(pushIn(50, 200, 1000)).toBe(58);
  expect(pushIn(960, 200, 1000)).toBe(-68);
  // One wider than the graph shows from its start.
  expect(pushIn(100, 400, 200)).toBe(108);
});
