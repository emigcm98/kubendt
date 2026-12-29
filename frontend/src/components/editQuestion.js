// What is asked before Operate gives way to Edit, null for nothing to ask.
// picked is what a menu opens it on, by its name: an entry beside others is
// easy to press by mistake, so it always asks. The switch asks only when the
// layout is not saved. That goes along as a change, or is lost where the editor
// opens on something else, a draft left there before or an empty namespace.
export const editQuestion = ({ picked, unsaved, lost }) => {
  if (!picked && !unsaved) return null;
  const lines = [];
  if (picked)
    lines.push('It opens selected in the editor. The lab stays as it is until you apply.');
  if (unsaved && lost) {
    lines.push(
      'What you moved or drew here is not saved, and Edit opens without it. Save the layout first to keep it.'
    );
  } else if (unsaved) {
    lines.push('What you moved or drew here is not saved. It goes along, as a change to apply.');
  }
  return {
    title: picked ? `Edit ${picked}?` : 'Go to Edit without saving the layout?',
    message: lines.join('\n'),
  };
};
