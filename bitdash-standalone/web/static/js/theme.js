// Seletor de tema (#47): claro, escuro ou seguir o sistema.
//
// - O script inline do layout aplica o tema antes do primeiro desenho.
// - Aqui: botões do cabeçalho, troca ao vivo, acompanhamento do sistema e
//   sincronização com app_settings.theme (só com o cofre desbloqueado; na tela
//   de desbloqueio vale apenas o localStorage).
// - Outras partes da página (ex.: gráficos) ouvem o evento "bd:themechange"
//   em document, com detail = { theme: "light"|"dark", pref: "light"|"dark"|"system" }.
(function () {
  "use strict";

  var KEY = "bitdash.theme";
  var root = document.documentElement;
  var mq = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;

  function valid(p) { return p === "light" || p === "dark" || p === "system"; }

  function stored() {
    try { var p = localStorage.getItem(KEY); return valid(p) ? p : null; } catch (e) { return null; }
  }

  function store(p) {
    try { localStorage.setItem(KEY, p); } catch (e) {}
  }

  function resolve(p) {
    return p === "dark" || (p === "system" && mq && mq.matches) ? "dark" : "light";
  }

  function reduceMotion() {
    return window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  }

  var fadeTimer;
  function apply(pref, animate) {
    if (!valid(pref)) pref = "system";
    var theme = resolve(pref);
    var changed = root.getAttribute("data-theme") !== theme;
    if (changed && animate && !reduceMotion()) {
      // Crossfade só de cores, para a troca não ser um salto de brilho.
      root.classList.add("bd-theme-switching");
      clearTimeout(fadeTimer);
      fadeTimer = setTimeout(function () { root.classList.remove("bd-theme-switching"); }, 300);
    }
    root.setAttribute("data-theme-pref", pref);
    root.setAttribute("data-theme", theme);
    document.querySelectorAll("[data-theme-choice]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-theme-choice") === pref));
    });
    if (changed) {
      document.dispatchEvent(new CustomEvent("bd:themechange", { detail: { theme: theme, pref: pref } }));
    }
  }

  // Páginas desbloqueadas têm o botão "Bloquear"; só elas falam com a API.
  function unlocked() { return !!document.querySelector("form.bd-lock"); }

  function save(pref) {
    if (!unlocked() || !window.fetch) return;
    fetch("/api/settings/theme", {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: "theme=" + encodeURIComponent(pref),
      credentials: "same-origin",
    }).catch(function () {});
  }

  // O localStorage é a escolha mais recente (pode ter sido feita na tela de
  // desbloqueio). Sem ele (outro navegador ou porta), vale o que está no cofre.
  function sync() {
    if (!unlocked() || !window.fetch) return;
    fetch("/api/settings/theme", { credentials: "same-origin", cache: "no-store" })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (data) {
        if (!data) return;
        var server = valid(data.theme) ? data.theme : "system";
        var local = stored();
        if (local === null) {
          store(server);
          apply(server, true);
        } else if (local !== server) {
          save(local);
        }
      })
      .catch(function () {});
  }

  function choose(pref) {
    store(pref);
    apply(pref, true);
    save(pref);
  }

  function boot() {
    apply(root.getAttribute("data-theme-pref") || stored() || "system", false);
    document.addEventListener("click", function (e) {
      var b = e.target.closest && e.target.closest("[data-theme-choice]");
      if (b) choose(b.getAttribute("data-theme-choice"));
    });
    if (mq) {
      var onSystem = function () {
        if (root.getAttribute("data-theme-pref") === "system") apply("system", true);
      };
      if (mq.addEventListener) mq.addEventListener("change", onSystem);
      else if (mq.addListener) mq.addListener(onSystem);
    }
    // Outra aba/janela do app mudou o tema.
    window.addEventListener("storage", function (e) {
      if (e.key === KEY) apply(valid(e.newValue) ? e.newValue : "system", true);
    });
    sync();
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
