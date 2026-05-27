/**
 * weather.js - 实时天气与天气预报模块
 * 包含：高德天气 API 调用、天气预报趋势图（ECharts）、
 *       天气图标映射、预报选择联动
 * 依赖：config.js (AMAP_KEY)
 */

var forecastData = null;
var forecastChartInstance = null;

function fetchWeather() {
  fetch('https://restapi.amap.com/v3/weather/weatherInfo?key=' + AMAP_KEY + '&city=420100&extensions=base')
    .then(function (r) { return r.json(); })
    .then(function (res) {
      if (res.status !== '1' || !res.lives || res.lives.length === 0) {
        document.getElementById('weatherLoading').textContent = '天气数据获取失败';
        return;
      }
      var d = res.lives[0];
      document.getElementById('wIcon').innerHTML = weatherToIcon(d.weather);
      document.getElementById('wTemp').innerHTML = d.temperature + '<sup>℃</sup>';
      document.getElementById('wTemp').style.color =
        parseFloat(d.temperature) >= 35 ? '#f87171' :
        parseFloat(d.temperature) >= 30 ? '#fbbf24' : '#f8fafc';
      document.getElementById('wWeather').textContent = d.weather;
      document.getElementById('wWind').textContent = d.winddirection + '风';
      document.getElementById('wPower').textContent = d.windpower + '级';
      document.getElementById('wHumidity').textContent = d.humidity + '%';
      document.getElementById('weatherTime').textContent = d.reporttime;
      document.getElementById('weatherLoading').style.display = 'none';
      document.getElementById('weatherContent').style.display = 'block';
    })
    .catch(function (e) {
      console.warn('天气获取失败:', e);
      document.getElementById('weatherLoading').textContent = '天气数据获取失败';
    });
}

function fetchForecast() {
  fetch('https://restapi.amap.com/v3/weather/weatherInfo?key=' + AMAP_KEY + '&city=420100&extensions=all')
    .then(function (r) { return r.json(); })
    .then(function (res) {
      if (res.status !== '1' || !res.forecasts || res.forecasts.length === 0) {
        console.warn('[天气预报] 获取失败: 无预报数据');
        return;
      }
      forecastData = res.forecasts[0];
      console.log('[天气预报] 已加载 ' + forecastData.casts.length + ' 天预报');
      populateForecastSelect();
      if (typeof updateForecastChart === 'function') updateForecastChart();
    })
    .catch(function (e) {
      console.warn('[天气预报] 获取失败:', e);
    });
}

function populateForecastSelect() {
  var container = document.getElementById('forecastList');
  if (!container) return;
  container.innerHTML = '';
  if (!forecastData || !forecastData.casts) return;

  var weekNames = ['日', '一', '二', '三', '四', '五', '六'];
  forecastData.casts.forEach(function (cast, idx) {
    var dateShort = cast.date.substring(5);
    var weekDay = weekNames[parseInt(cast.week) % 7];

    var dateLabel = document.createElement('div');
    dateLabel.className = 'forecast-date';
    dateLabel.textContent = dateShort + ' 周' + weekDay;

    var row = document.createElement('div');
    row.className = 'forecast-row';
    row.dataset.date = cast.date;
    row.dataset.idx = idx;

    var dayHalf = document.createElement('div');
    dayHalf.className = 'forecast-half forecast-half-day';
    dayHalf.dataset.period = 'day';
    dayHalf.innerHTML =
      '<div class="forecast-icon">' + weatherToIcon(cast.dayweather) + '</div>' +
      '<div class="forecast-text">' +
        '<span class="forecast-temp forecast-temp-day">' + cast.daytemp + '℃ ' + cast.dayweather + '</span>' +
        '<span class="forecast-wind">' + cast.daywind + '风 ' + cast.daypower + '级</span>' +
      '</div>';

    var nightHalf = document.createElement('div');
    nightHalf.className = 'forecast-half forecast-half-night';
    nightHalf.dataset.period = 'night';
    nightHalf.innerHTML =
      '<div class="forecast-icon">' + weatherToIcon(cast.nightweather) + '</div>' +
      '<div class="forecast-text">' +
        '<span class="forecast-temp forecast-temp-night">' + cast.nighttemp + '℃ ' + cast.nightweather + '</span>' +
        '<span class="forecast-wind">' + cast.nightwind + '风 ' + cast.nightpower + '级</span>' +
      '</div>';

    row.appendChild(dayHalf);
    row.appendChild(nightHalf);

    container.appendChild(dateLabel);
    container.appendChild(row);
  });
}

function initForecastChart() {
  var dom = document.getElementById('forecastChart');
  if (!dom || typeof echarts === 'undefined') return;
  forecastChartInstance = echarts.init(dom, null, { renderer: 'canvas' });
  updateForecastChart();
}

function updateForecastChart() {
  if (!forecastChartInstance || !forecastData || !forecastData.casts) return;
  var casts = forecastData.casts;
  var dates = casts.map(function(c) { return c.date.substring(5); });
  var dayTemps = casts.map(function(c) { return parseInt(c.daytemp); });
  var nightTemps = casts.map(function(c) { return parseInt(c.nighttemp); });

  forecastChartInstance.setOption({
    grid: { top: 20, right: 12, bottom: 24, left: 32 },
    tooltip: {
      trigger: 'axis',
      backgroundColor: 'rgba(15,23,42,0.85)',
      borderColor: 'rgba(125,211,252,0.3)',
      textStyle: { color: '#e2e8f0', fontSize: 10, fontFamily: 'Microsoft YaHei' },
      axisPointer: { lineStyle: { color: 'rgba(125,211,252,0.2)' } }
    },
    legend: {
      show: true, top: 0, right: 0,
      textStyle: { color: '#94a3b8', fontSize: 9 },
      itemWidth: 16, itemHeight: 2,
      data: ['白天', '夜间']
    },
    xAxis: {
      type: 'category', data: dates, boundaryGap: false,
      axisLine: { lineStyle: { color: 'rgba(125,211,252,0.15)' } },
      axisLabel: { color: '#94a3b8', fontSize: 9 },
      axisTick: { show: false }
    },
    yAxis: {
      type: 'value',
      axisLine: { show: false },
      axisTick: { show: false },
      splitLine: { lineStyle: { color: 'rgba(125,211,252,0.08)' } },
      axisLabel: { color: '#64748b', fontSize: 9, formatter: '{value}°' }
    },
    series: [
      {
        name: '白天', type: 'line', smooth: true,
        data: dayTemps,
        lineStyle: { color: '#38bdf8', width: 2, shadowColor: 'rgba(56,189,248,0.4)', shadowBlur: 6 },
        itemStyle: { color: '#38bdf8' },
        areaStyle: {
          color: {
            type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
            colorStops: [
              { offset: 0, color: 'rgba(56,189,248,0.25)' },
              { offset: 1, color: 'rgba(56,189,248,0.02)' }
            ]
          }
        },
        symbol: 'circle', symbolSize: 5
      },
      {
        name: '夜间', type: 'line', smooth: true,
        data: nightTemps,
        lineStyle: { color: '#a78bfa', width: 2, shadowColor: 'rgba(167,139,250,0.4)', shadowBlur: 6 },
        itemStyle: { color: '#a78bfa' },
        areaStyle: {
          color: {
            type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
            colorStops: [
              { offset: 0, color: 'rgba(167,139,250,0.25)' },
              { offset: 1, color: 'rgba(167,139,250,0.02)' }
            ]
          }
        },
        symbol: 'circle', symbolSize: 5
      }
    ]
  });
}

function weatherToIcon(weather) {
  if (!weather) return '&#9728;&#65039;';
  if (weather.indexOf('晴') >= 0) return '&#9728;&#65039;';
  if (weather.indexOf('云') >= 0 || weather.indexOf('阴') >= 0) return '&#9729;&#65039;';
  if (weather.indexOf('雨') >= 0 && weather.indexOf('小') >= 0) return '&#127782;&#65039;';
  if (weather.indexOf('雨') >= 0) return '&#127783;&#65039;';
  if (weather.indexOf('雪') >= 0) return '&#127784;&#65039;';
  if (weather.indexOf('雷') >= 0) return '&#9889;';
  if (weather.indexOf('雾') >= 0 || weather.indexOf('霾') >= 0) return '&#127787;&#65039;';
  return '&#9728;&#65039;';
}
