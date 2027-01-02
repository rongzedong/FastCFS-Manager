package manager

import (
	"net/http"
)

const dashboardHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>FastCFS Manager</title>
<style>
:root{font-family:system-ui,sans-serif;color:#17212b;background:#f4f7fa}body{max-width:1100px;margin:2rem auto;padding:0 1rem}h1{margin-bottom:.3rem}p{color:#52606d}.panel,.cluster{background:white;border:1px solid #dce3ea;border-radius:8px;padding:1rem;margin:1rem 0}input,textarea,select,button{font:inherit;padding:.55rem;margin:.25rem;border:1px solid #bbc7d1;border-radius:5px}textarea{display:block;width:min(100%,850px);min-height:130px;font-family:monospace}button{background:#0759a5;color:white;border:0;cursor:pointer}button.secondary{background:#536575}.actions{display:flex;flex-wrap:wrap;align-items:center}.node{padding:.3rem 0;border-bottom:1px solid #eee}.error{color:#b42318;white-space:pre-wrap}.ok{color:#087443}pre{white-space:pre-wrap;background:#f4f7fa;padding:.6rem;border-radius:5px}
</style>
</head>
<body>
<h1>FastCFS Manager</h1>
<p>集群配置、节点状态与服务操作。首次使用请先配置 SSH known_hosts 和免密 sudo。</p>
<section class="panel">
<label>API Token（仅在配置了 FCFS_MANAGER_TOKEN 时需要）
<input id="token" type="password" autocomplete="off" placeholder="Bearer token">
</label><button class="secondary" onclick="saveToken()">保存</button>
</section>
<section class="panel">
<h2>登记集群</h2>
<p>提交 JSON；示例：<code>{"id":"prod","name":"生产集群","nodes":[{"id":"node1","host":"10.0.0.11","user":"ops","modules":["fdir","fstore","auth","vote","fuseclient"]}]}</code></p>
<textarea id="cluster-json">{"id":"prod","name":"生产集群","nodes":[{"id":"node1","host":"10.0.0.11","user":"ops","modules":["fdir","fstore","auth","vote","fuseclient"]}]}</textarea>
<button onclick="createCluster()">创建集群</button>
</section>
<div id="message"></div>
<section id="clusters"></section>
<script>
const $=id=>document.getElementById(id);
$('token').value=localStorage.getItem('fcfsManagerToken')||'';
function saveToken(){localStorage.setItem('fcfsManagerToken',$('token').value);loadClusters()}
async function api(path,options={}){options.headers={...(options.headers||{}),'Content-Type':'application/json'};const token=localStorage.getItem('fcfsManagerToken');if(token)options.headers.Authorization='Bearer '+token;const response=await fetch(path,options);const text=await response.text();let data;try{data=text?JSON.parse(text):null}catch{data=text}if(!response.ok)throw new Error(data&&data.error?data.error:response.statusText);return data}
function show(message,error=false){$('message').innerHTML='<p class="'+(error?'error':'ok')+'"></p>';$('message').firstChild.textContent=message}
async function createCluster(){try{await api('/api/clusters',{method:'POST',body:$('cluster-json').value});show('集群已创建');loadClusters()}catch(e){show(e.message,true)}}
async function operation(id,action,module=''){if(action==='stop'&&!confirm('确认停止所选模块服务？'))return;try{const result=await api('/api/clusters/'+encodeURIComponent(id)+'/operations',{method:'POST',body:JSON.stringify({action,module})});show('任务已提交：'+result.id);const card=[...document.querySelectorAll('.cluster')].find(item=>item.dataset.clusterId===id);if(card)pollOperation(id,result.id,card)}catch(e){show(e.message,true)}}
async function pollOperation(clusterId,operationId,card){const output=card.querySelector('.results');for(let i=0;i<120;i++){try{const result=await api('/api/operations/'+encodeURIComponent(operationId));output.textContent=JSON.stringify(result,null,2);if(['succeeded','failed','interrupted'].includes(result.state)){show('任务 '+result.state);return}}catch(e){show(e.message,true);return}await new Promise(resolve=>setTimeout(resolve,1000))}show('任务仍在运行，可通过任务历史查看进度')}
async function saveConfig(id,textarea,card){try{const config=JSON.parse(textarea.value);const result=await api('/api/clusters/'+encodeURIComponent(id)+'/config',{method:'PUT',body:JSON.stringify(config)});card.querySelector('h3').textContent='配置版本 '+result.version;show('配置版本 '+result.version+' 已保存；保存不会自动分发或重启服务。')}catch(e){show(e.message,true)}}
async function importConfig(id,textarea){try{const config=await api('/api/clusters/'+encodeURIComponent(id)+'/config/import-node1',{method:'POST'});textarea.value=JSON.stringify(config,null,2);show('已从 node1 和各节点读取当前配置；请检查共享配置与节点覆盖后，再保存新配置版本。')}catch(e){show(e.message,true)}}
async function loadClusters(){try{const clusters=await api('/api/clusters');const root=$('clusters');root.innerHTML='';for(const c of clusters){const section=document.createElement('section');section.className='cluster';section.dataset.clusterId=c.id;section.innerHTML='<h2></h2><div class="nodes"></div><div class="actions"><select class="module"><option>fdir</option><option>fstore</option><option>auth</option><option>vote</option><option>fuseclient</option></select><button data-action="status">状态</button><button data-action="start">启动</button><button data-action="stop">停止</button><button data-action="restart">重启</button><button data-action="sync-config">同步配置</button><button class="secondary" data-action="history">任务历史</button></div><h3>配置版本 '+c.config_version+'</h3><p>配置 bundle JSON，示例见 README 的 REST API 一节。</p><textarea class="config"></textarea><button class="secondary import-config">从 node1 导入当前配置</button><button class="secondary save-config">保存新配置版本</button><pre class="results"></pre>';section.querySelector('h2').textContent=c.name+' ('+c.id+')';const details=await api('/api/clusters/'+encodeURIComponent(c.id));const nodes=section.querySelector('.nodes');for(const n of details.nodes){const row=document.createElement('div');row.className='node';row.textContent=n.id+' — '+n.user+'@'+n.host+':'+n.port+' — '+n.modules.join(', ');nodes.appendChild(row)}for(const button of section.querySelectorAll('[data-action]'))button.onclick=()=>operation(c.id,button.dataset.action,section.querySelector('.module').value);section.querySelector('[data-action="status"]').onclick=()=>operation(c.id,'status','');section.querySelector('.save-config').onclick=()=>saveConfig(c.id,section.querySelector('.config'),section);section.querySelector('.import-config').onclick=()=>importConfig(c.id,section.querySelector('.config'));section.querySelector('[data-action="history"]').onclick=async()=>{try{const items=await api('/api/clusters/'+encodeURIComponent(c.id)+'/operations');section.querySelector('.results').textContent=JSON.stringify(items,null,2)}catch(e){show(e.message,true)}};root.appendChild(section)}if(clusters.length===0)root.innerHTML='<section class="panel">尚未登记集群。</section>'}catch(e){show(e.message,true)}}
loadClusters();
</script>
</body>
</html>`

func serveUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(dashboardHTML))
}
