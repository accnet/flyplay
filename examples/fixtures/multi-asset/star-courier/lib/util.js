export function report(name, ok, detail) {
  const li = document.createElement('li');
  li.className = ok ? 'ok' : 'fail';
  li.dataset.check = name;
  li.dataset.ok = String(ok);
  li.textContent = name + ': ' + (ok ? 'ok' : 'FAILED') + (detail ? ' (' + detail + ')' : '');
  document.getElementById('checks').appendChild(li);
}
