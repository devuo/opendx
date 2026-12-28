'use strict';

const icon = path => '<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="' + path + '"/></svg>';
const icons = [
  'M13 2 4 14h7l-1 8 10-13h-8z',
  'M3 4h18v16H3z M3 17l6-6 5 5 3-3 4 4 M15 8h1v1h-1z',
  'M3 4h18v16H3z M7 9l3 3-3 3 M13 15h4',
  'M8 3v18 M16 3v18 M3 8h18 M3 16h18',
  'M12 16V3m-5 5 5-5 5 5M4 14v6h16v-6',
  'M3 7h5m5 0h8M3 17h9m5 0h4M8 5h5v4H8zM12 15h5v4h-5z',
  'M4 5h16v16H4z M4 10h16 M8 3v4 M16 3v4 M9 15l2 2 4-4',
  'M4 20V10m7 10V4m7 16v-7',
  'M7 3v5m10-5v5M5 8h14v2a7 7 0 0 1-14 0zM12 17v4',
  'M2 12h5l3-9 4 18 3-9h5',
  'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M9 9a3 3 0 1 1 4 3l-1 1v1m0 3v.2'
];
const menu = document.querySelector('#menu');
const nav = document.querySelector('nav');
const links = [...nav.querySelectorAll('a[href^="#"]')];
const sections = links.map(a => document.querySelector(a.hash));
if (!document.querySelector('.guide')) links.forEach((a,i) => a.insertAdjacentHTML('afterbegin',icon(icons[i])));
function toggle(open) {
  nav.classList.toggle('open',open);
  menu.setAttribute('aria-expanded',String(open));
}
menu.onclick = () => toggle(!nav.classList.contains('open'));
nav.onclick = () => toggle(false);
document.addEventListener('keydown', e => {
  if(e.key === 'Escape' && nav.classList.contains('open')) { toggle(false); menu.focus(); }
});
function highlight() {
  const end = scrollY + innerHeight >= document.documentElement.scrollHeight - 3;
  const index = end ? links.length - 1 : sections.findLastIndex(section => section.getBoundingClientRect().top <= 114);
  links.forEach((a,i) => i === index ? a.setAttribute('aria-current','location') : a.removeAttribute('aria-current'));
}
addEventListener('scroll',highlight,{passive:true});
highlight();

for (const pre of document.querySelectorAll('pre:not(.sample)')) {
  const code = pre.querySelector('code');
  const bar = document.createElement('div');
  bar.className = 'bar';
  bar.textContent = 'Shell';
  const copy = document.createElement('button');
  copy.setAttribute('aria-label','Copy command');
  const label = icon('M9 9h12v12H9zM15 5V3H3v12h2') + 'Copy';
  copy.innerHTML = label;
  copy.onclick = async () => {
    try {
      await navigator.clipboard.writeText(code.textContent);
      copy.textContent = 'Copied';
    } catch {
      const selection = getSelection();
      selection.selectAllChildren(code);
      copy.textContent = 'Selected';
    }
    setTimeout(() => copy.innerHTML = label,1800);
  };
  bar.append(copy);
  pre.prepend(bar);
}

const descriptions = [
  'Overview with published Snapshots and Experience Index trends',
  'People, Team assignments and Admin access',
  'Snapshot settings with eligibility, schedule and lifecycle messages',
  'The first survey step asks Respondents to rate Drivers',
  'Results summary with Snapshot filters and comparisons'
];
const viewer = document.querySelector('dialog');
for (const shot of document.querySelectorAll('.shot')) {
  const image = shot.querySelector('img');
  const figure = shot.closest('figure');
  const caption = figure.querySelector('figcaption');
  const buttons = [...figure.querySelectorAll('.tabs a')].map((a,i) => {
    const button = document.createElement('button');
    button.textContent = a.textContent;
    button.setAttribute('aria-pressed',String(i===0));
    button.onclick = () => {
      buttons.forEach(b => b.setAttribute('aria-pressed',String(b===button)));
      shot.href = a.href;
      image.src = a.href;
      image.alt = caption.textContent = descriptions[i];
    };
    a.replaceWith(button);
    return button;
  });
  shot.onclick = e => {
    e.preventDefault();
    const full = viewer.querySelector('img');
    full.src = image.src;
    full.alt = image.alt;
    viewer.showModal();
  };
}
viewer.onclick = e => { if (e.target.tagName !== 'IMG') viewer.close(); };
