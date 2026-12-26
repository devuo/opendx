const questionEditor = document.querySelector("[data-question-editor]");

if (questionEditor) {
  const item = questionEditor.querySelector("[data-preview-item]");
  const vote = questionEditor.querySelector("[data-preview-vote]");
  const options = questionEditor.querySelector("[data-preview-options]");
  const list = questionEditor.querySelector("[data-option-list]");
  const template = questionEditor.querySelector("[data-new-option]");
  const render = text => text.replaceAll("{company}", () => questionEditor.dataset.company);

  function updateOptions() {
    const labels = Array.from(list.querySelectorAll('[name="option_label"]'), input => {
      const label = document.createElement("label");
      label.className = "inline-flex items-center gap-1";
      const choice = document.createElement("input");
      choice.type = options.dataset.kind === "allocation" ? "number" : "radio";
      choice.disabled = true;
      const text = document.createElement("span");
      text.textContent = input.value;
      label.append(choice, text);
      return label;
    });
    options.replaceChildren(...labels);
  }

  questionEditor.addEventListener("input", ({ target }) => {
    if (target.name === "survey_item") item.textContent = render(target.value);
    if (target.name === "vote_label") vote.textContent = render(target.value);
    if (target.name === "option_label") updateOptions();
  });

  if (template) {
    questionEditor.querySelector("[data-add-option]").addEventListener("click", () => {
      list.append(template.content.cloneNode(true));
      list.lastElementChild.querySelector('[name="option_label"]').focus();
      updateOptions();
    });
    list.addEventListener("click", ({ target }) => {
      const row = target.closest("[data-option-row]");
      switch (target.dataset.optionAction) {
        case "remove":
          if (list.children.length > 2) row.remove();
          break;
        case "up":
          if (row.previousElementSibling) row.previousElementSibling.before(row);
          target.focus();
          break;
        case "down":
          if (row.nextElementSibling) row.nextElementSibling.after(row);
          target.focus();
          break;
        default:
          return;
      }
      updateOptions();
    });
  }
}
