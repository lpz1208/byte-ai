/**
 * api-client.js - AI 自然语言理解 API 客户端
 * 仅连接后端 AI 理解功能，路径规划、天气、积水分析均使用前端实现
 */

var API_BASE_URL = 'http://localhost:8080/api';

// AI 自然语言理解 API
var AIAPI = {
  /**
   * 自然语言理解
   * 解析用户的导航查询
   * 返回: { start, end, mode, confidence, message }
   */
  understand: function(query) {
    return fetch(API_BASE_URL + '/navigation/understand', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json'
      },
      body: JSON.stringify({ query: query })
    })
    .then(function(res) { return res.json(); });
  }
};

// AI 导航助手（仅使用后端 AI 理解，路径规划由前端完成）
var AINavigationAssistant = {
  /**
   * 处理用户输入
   * 1. 调用后端 AI 理解用户意图
   * 2. 返回理解结果，由前端调用路径规划
   */
  processQuery: function(query) {
    console.log('🤖 AI 理解: ' + query);

    return AIAPI.understand(query)
      .then(function(response) {
        console.log('✅ AI 响应:', response);

        if (response.confidence < 0.5) {
          // 置信度低，显示建议
          showSuggestions(response.suggestions);
          return null;
        }

        // 返回 AI 理解结果，由前端处理路径规划
        return response;
      })
      .catch(function(error) {
        console.error('❌ API 错误:', error);
        showFallbackMessage();
        throw error;
      });
  }
};

// 显示建议
function showSuggestions(suggestions) {
  if (!suggestions || suggestions.length === 0) return;

  var aiChatInput = document.getElementById('aiChatInput');
  if (aiChatInput) {
    aiChatInput.placeholder = '建议: ' + suggestions[0];
  }

  // 显示 Toast
  var toast = document.createElement('div');
  toast.className = 'ai-suggestion-toast';
  toast.innerHTML = '<strong>试试这样说：</strong><br>' +
    suggestions.map(function(s) { return '• ' + s; }).join('<br>');
  toast.style.cssText = 'position:fixed;bottom:220px;left:16px;z-index:200;' +
    'padding:12px 16px;background:rgba(99,102,241,0.9);border-radius:12px;' +
    'color:#fff;font-size:12px;max-width:280px;box-shadow:0 10px 40px rgba(0,0,0,0.3);' +
    'animation:slideIn 0.3s ease;';
  document.body.appendChild(toast);

  setTimeout(function() {
    toast.style.opacity = '0';
    setTimeout(function() { if (toast.parentNode) toast.remove(); }, 300);
  }, 5000);
}

// 显示降级消息
function showFallbackMessage() {
  var toast = document.createElement('div');
  toast.textContent = '⚠️ 后端服务未启动，使用本地模式';
  toast.style.cssText = 'position:fixed;top:80px;right:16px;z-index:200;' +
    'padding:12px 16px;background:rgba(239,68,68,0.9);border-radius:8px;' +
    'color:#fff;font-size:12px;';
  document.body.appendChild(toast);

  setTimeout(function() {
    toast.style.opacity = '0';
    setTimeout(function() { if (toast.parentNode) toast.remove(); }, 300);
  }, 3000);
}

// 检查后端健康状态
function checkBackendHealth() {
  return fetch(API_BASE_URL + '/health')
    .then(function(res) { return res.ok; })
    .catch(function() { return false; });
}

// 初始化 API 客户端
document.addEventListener('DOMContentLoaded', function() {
  checkBackendHealth().then(function(healthy) {
    if (healthy) {
      console.log('%c✅ AI 服务已连接', 'color: #4ade80; font-weight: bold');
    } else {
      console.log('%c⚠️ AI 服务未启动，自然语言理解功能不可用', 'color: #f59e0b; font-weight: bold');
    }
  });
});

// 暴露全局 API（仅 AI 功能）
window.BackendAPI = {
  AI: AINavigationAssistant,
  AIAPI: AIAPI
};

console.log('%c🔌 AI API 客户端已加载', 'color: #818cf8; font-weight: bold');
console.log('%c使用方式:', 'color: #94a3b8');
console.log('  BackendAPI.AI.processQuery("我要去篮球场")');
console.log('%c注意: 路径规划、天气、积水分析均使用前端实现', 'color: #94a3b8');
