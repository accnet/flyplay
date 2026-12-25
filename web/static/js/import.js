// Add Game: drag and drop / file picker upload with progress.
(function () {
  'use strict';
  var drop = document.getElementById('drop');
  if (!drop) return;
  var input = document.getElementById('file'), bar = document.getElementById('bar');
  var state = document.getElementById('upload-state'), text = document.getElementById('upload-text'), errBox = document.getElementById('upload-error');
  var busy = false;

  function fail(msg) { busy = false; state.hidden = true; errBox.textContent = msg; errBox.hidden = false; input.value = ''; }

  function upload(file) {
    if (busy || !file) return;
    errBox.hidden = true;
    var max = Number(drop.dataset.maxMb) * 1024 * 1024;
    if (file.size > max) return fail('This file is ' + Math.ceil(file.size / 1048576) + ' MB. Uploads are limited to ' + drop.dataset.maxMb + ' MB.');
    if (!/\.(zip|html?)$/i.test(file.name)) return fail('Choose a .zip package or a single .html file.');
    busy = true;
    state.hidden = false; bar.style.width = '0%'; text.textContent = 'Uploading ' + file.name + '…';
    var fd = new FormData(); fd.append('file', file);
    var xhr = new XMLHttpRequest();
    xhr.open('POST', drop.dataset.upload);
    xhr.setRequestHeader('X-CSRF-Token', document.querySelector('meta[name=csrf]').content);
    xhr.setRequestHeader('Accept', 'application/json');
    xhr.upload.onprogress = function (e) {
      if (!e.lengthComputable) return;
      var p = Math.round(e.loaded * 100 / e.total);
      bar.style.width = p + '%';
      bar.parentNode.setAttribute('aria-valuenow', p);
      text.textContent = p < 100 ? 'Uploading ' + file.name + '… ' + p + '%' : 'Checking the package…';
    };
    xhr.onload = function () {
      var j = {};
      try { j = JSON.parse(xhr.responseText); } catch (e) { /* not JSON */ }
      if (xhr.status === 200 && j.next) { location.href = j.next; return; }
      fail(j.error || 'The upload failed (' + xhr.status + ').');
    };
    xhr.onerror = function () { fail('The upload was interrupted. Check the connection and try again.'); };
    xhr.send(fd);
  }

  input.addEventListener('change', function () { upload(input.files[0]); });
  ['dragenter', 'dragover'].forEach(function (ev) {
    drop.addEventListener(ev, function (e) { e.preventDefault(); drop.classList.add('over'); });
  });
  ['dragleave', 'drop'].forEach(function (ev) {
    drop.addEventListener(ev, function (e) { e.preventDefault(); drop.classList.remove('over'); });
  });
  drop.addEventListener('drop', function (e) { upload(e.dataTransfer.files[0]); });
  // Dropping anywhere on the page should not navigate away to the file.
  window.addEventListener('dragover', function (e) { e.preventDefault(); });
  window.addEventListener('drop', function (e) { e.preventDefault(); });
})();
