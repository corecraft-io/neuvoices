// 法律静态页的页面访问计数与展示
(function () {
  var el = document.getElementById('nv-page-views')
  if (!el) return
  fetch('/api/v1/stats/visit', { method: 'POST', credentials: 'include' })
    .then(function (r) {
      return r.ok ? r.json() : null
    })
    .then(function (data) {
      if (data && data.pageViews != null) {
        var n = Number(data.pageViews)
        if (isFinite(n)) el.textContent = n.toLocaleString('zh-CN')
      }
    })
    .catch(function () {})
})()
