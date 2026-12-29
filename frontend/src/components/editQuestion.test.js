import { editQuestion } from './editQuestion';

test('the switch asks only about a layout not saved', () => {
  expect(editQuestion({})).toBeNull();
  expect(editQuestion({ lost: true })).toBeNull();
  expect(editQuestion({ unsaved: true }).message).toMatch(/goes along/);
  expect(editQuestion({ unsaved: true, lost: true }).message).toMatch(/opens without it/);
});

test('a menu always asks, naming what it is of', () => {
  expect(editQuestion({ picked: 'h1' })).toEqual({
    title: 'Edit h1?',
    message: expect.not.stringMatching(/not saved/),
  });
  expect(editQuestion({ picked: 'h1', unsaved: true, lost: true }).message).toMatch(
    /until you apply\.\n.*opens without it/
  );
});
