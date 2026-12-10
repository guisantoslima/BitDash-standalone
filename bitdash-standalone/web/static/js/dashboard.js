// Painel (#36): desenha os gráficos a partir do JSON em #dash-data.
// Roda no carregamento e de novo a cada troca de período via HTMX.
(function () {
  "use strict";

  var charts = [];
  var brl, brlCompact;
  function setCurrency(code) {
    // Moeda base escolhida na abertura do app (BRL, USD ou EUR), formato pt-BR.
    code = /^(BRL|USD|EUR)$/.test(code || "") ? code : "BRL";
    brl = new Intl.NumberFormat("pt-BR", { style: "currency", currency: code });
    brlCompact = new Intl.NumberFormat("pt-BR", {
      style: "currency", currency: code, notation: "compact", maximumFractionDigits: 1,
    });
  }
  setCurrency("BRL");
  var pct = new Intl.NumberFormat("pt-BR", { maximumFractionDigits: 1 });

  function css(el, name) {
    return getComputedStyle(el).getPropertyValue(name).trim();
  }

  function withAlpha(color, alpha) {
    // Aceita #rrggbb; outras formas voltam sem transparência.
    var m = /^#([0-9a-f]{6})$/i.exec(color);
    if (!m) return color;
    var n = parseInt(m[1], 16);
    return "rgba(" + (n >> 16) + "," + ((n >> 8) & 255) + "," + (n & 255) + "," + alpha + ")";
  }

  function destroy() {
    charts.forEach(function (c) { c.destroy(); });
    charts = [];
  }

  function render(instant) {
    destroy();
    var root = document.getElementById("dash");
    var dataEl = document.getElementById("dash-data");
    if (!root || !dataEl || typeof Chart === "undefined") return;

    var data;
    try { data = JSON.parse(dataEl.textContent || "null"); } catch (e) { return; }
    if (!data || !data.months) return;
    setCurrency(data.currency);

    var t = {
      text: css(root, "--dash-text"),
      text2: css(root, "--dash-text-2"),
      sep: css(root, "--dash-sep"),
      surface: css(root, "--dash-surface"),
      accent: css(root, "--dash-accent"),
      neutral: css(root, "--bd-series-neutral"),
      font: getComputedStyle(root).fontFamily,
    };

    Chart.defaults.font.family = t.font;
    Chart.defaults.font.size = 12;
    Chart.defaults.color = t.text2;
    var reduce = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    Chart.defaults.animation.duration = reduce || instant ? 0 : 400;

    var tooltip = {
      backgroundColor: t.surface,
      titleColor: t.text,
      bodyColor: t.text,
      borderColor: t.sep,
      borderWidth: 1,
      padding: 10,
      cornerRadius: 10,
      boxPadding: 4,
      usePointStyle: true,
    };
    var yAxis = {
      beginAtZero: true,
      border: { display: false },
      grid: { color: t.sep, drawTicks: false },
      ticks: { padding: 8, maxTicksLimit: 5, callback: function (v) { return brlCompact.format(v); } },
    };
    var xAxis = {
      border: { display: false },
      grid: { display: false },
      ticks: { maxRotation: 0, autoSkip: true, autoSkipPadding: 12 },
    };

    var invested = document.getElementById("chart-invested");
    if (invested) {
      charts.push(new Chart(invested, {
        type: "line",
        data: {
          labels: data.months,
          datasets: [{
            label: "Investido acumulado",
            data: data.invested,
            borderColor: t.accent,
            backgroundColor: withAlpha(t.accent, 0.1),
            fill: true,
            borderWidth: 2,
            tension: 0.3,
            pointRadius: data.months.length === 1 ? 4 : 0,
            pointHoverRadius: 5,
            pointBackgroundColor: t.accent,
            pointBorderColor: t.surface,
            pointBorderWidth: 2,
          }],
        },
        options: {
          maintainAspectRatio: false,
          interaction: { mode: "index", intersect: false },
          plugins: {
            legend: { display: false },
            tooltip: Object.assign({}, tooltip, {
              callbacks: { label: function (c) { return " " + brl.format(c.parsed.y); } },
            }),
          },
          scales: { x: xAxis, y: yAxis },
        },
      }));
    }

    var flows = document.getElementById("chart-flows");
    if (flows) {
      var bar = {
        borderRadius: { topLeft: 4, topRight: 4 },
        borderSkipped: "bottom",
        maxBarThickness: 24,
        categoryPercentage: 0.6,
        barPercentage: 0.9,
      };
      charts.push(new Chart(flows, {
        type: "bar",
        data: {
          labels: data.months,
          datasets: [
            Object.assign({ label: "Entradas", data: data.entries, backgroundColor: t.accent }, bar),
            Object.assign({ label: "Retiradas", data: data.withdrawals, backgroundColor: t.neutral }, bar),
          ],
        },
        options: {
          maintainAspectRatio: false,
          interaction: { mode: "index", intersect: false },
          plugins: {
            legend: { display: false },
            tooltip: Object.assign({}, tooltip, {
              callbacks: { label: function (c) { return " " + c.dataset.label + ": " + brl.format(c.parsed.y); } },
            }),
          },
          scales: { x: xAxis, y: yAxis },
        },
      }));
    }

    var alloc = document.getElementById("chart-allocation");
    if (alloc && data.allocation && data.allocation.length) {
      var total = data.allocation.reduce(function (s, a) { return s + a.value; }, 0);
      var center = {
        id: "center",
        // afterDatasetsDraw (e não afterDraw): o total fica entre as fatias e o
        // tooltip; com afterDraw ele era pintado por cima da caixa do tooltip.
        afterDatasetsDraw: function (chart) {
          var meta = chart.getDatasetMeta(0);
          if (!meta.data.length) return;
          var p = meta.data[0];
          var ctx = chart.ctx;
          ctx.save();
          ctx.textAlign = "center";
          ctx.fillStyle = t.text2;
          ctx.font = "500 12px " + t.font;
          ctx.fillText("Total", p.x, p.y - 8);
          ctx.fillStyle = t.text;
          ctx.font = "600 17px " + t.font;
          ctx.fillText(brlCompact.format(total), p.x, p.y + 12);
          ctx.restore();
        },
      };
      charts.push(new Chart(alloc, {
        type: "doughnut",
        data: {
          labels: data.allocation.map(function (a) { return a.symbol; }),
          datasets: [{
            data: data.allocation.map(function (a) { return a.value; }),
            backgroundColor: data.allocation.map(function (a) { return css(root, "--bd-series-" + a.slot); }),
            borderColor: t.surface,
            borderWidth: 2,
            hoverOffset: 4,
          }],
        },
        options: {
          maintainAspectRatio: false,
          cutout: "70%",
          plugins: {
            legend: { display: false },
            tooltip: Object.assign({}, tooltip, {
              callbacks: {
                label: function (c) {
                  var a = data.allocation[c.dataIndex];
                  return " " + a.name + ": " + brl.format(a.value) + " (" + pct.format(a.share) + "%)";
                },
              },
            }),
          },
        },
        plugins: [center],
      }));
    }
  }

  function boot() {
    render();
    document.body.addEventListener("htmx:afterSettle", function (e) {
      if (e.target && (e.target.id === "dash-body" || document.getElementById("dash-body"))) render(false);
    });
    // Tema trocado no cabeçalho ou pelo sistema (#47): redesenha com as
    // cores novas, sem animar as séries de novo.
    document.addEventListener("bd:themechange", function () { render(true); });
  }

  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", boot);
  else boot();
})();
