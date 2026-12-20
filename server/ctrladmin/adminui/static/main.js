for (const input of document.querySelectorAll("input.auto-submit, select.auto-submit") || []) {
  input.onchange = (e) => e.target.form.submit();
}

for (const copy of document.querySelectorAll("input[data-copy]")) {
  const field = document.getElementById(copy.dataset.copy);
  field.onclick = () => field.select();
  copy.onclick = async () => {
    field.select();
    try {
      await navigator.clipboard.writeText(field.value);
      copy.value = "copied";
    } catch {
      copy.value = "copy manually";
    }
  };
}
