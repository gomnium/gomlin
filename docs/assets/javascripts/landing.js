// The first line is rendered by Zensical, including when scripts are disabled.
function initLanding() {
  const copy = document.querySelector(".landing-copy");
  if (!copy || copy.querySelector(".landing-typed")) return;
  const messages = Array.from(copy.querySelectorAll(".landing-measure"), line =>
    line.textContent
  ).filter(Boolean);
  if (messages.length < 2) return;

  const motion = matchMedia("(prefers-reduced-motion: reduce)");
  const line = document.createElement("span");
  line.className = "landing-typed";
  line.setAttribute("aria-hidden", "true");
  copy.append(line);
  const first = copy.querySelector(".landing-first");
  let timer;
  function start() {
    clearTimeout(timer);
    first.style.opacity = motion.matches ? "1" : "0";
    line.hidden = motion.matches;
    if (motion.matches) return;
    let index = 0;
    let length = messages[0].length;
    let deleting = true;
    line.textContent = messages[0];
    function tick() {
      if (!line.isConnected) return;
      length += deleting ? -1 : 1;
      line.textContent = messages[index].slice(0, length);
      let delay = deleting ? 22 : 48;
      if (!length) {
        index = (index + 1) % messages.length;
        deleting = false;
        delay = 350;
      } else if (length === messages[index].length) {
        deleting = true;
        delay = 3200;
      }
      timer = setTimeout(tick, delay);
    }
    timer = setTimeout(tick, 3200);
  }
  start();
  motion.addEventListener("change", start);
}
initLanding();
