<?php
// Offline compatibility adapter. Load only the old pure policy/renderer
// classes, without bootstrapping Laravel, a DB, queue or cache.
use App\Services\NodeEntryPoolService as Policy;
use App\Services\NodeSecurity\UaClassifierService as Classifier;
use App\Protocols\FastCatV1;

if (PHP_SAPI !== 'cli') { exit(1); }
ini_set('display_errors','0');
ini_set('log_errors','0');
set_error_handler(static function($n,$msg) { if (error_reporting() & $n) throw new RuntimeException('legacy render warning'); });
set_exception_handler(static function(Throwable $e) {
    fwrite(STDERR, get_class($e).' '.basename($e->getFile()).'@'.$e->getLine()."\n");
    exit(1);
});
function base_path(){ return is_dir(__DIR__.'/FC-Board') ? __DIR__.'/FC-Board' : dirname(__DIR__,3).'/FC-Board'; }
function config($key,$fallback=null){ return $GLOBALS['config'][$key]??$fallback; }
function app($type){ if ($type!==App\Services\FastCatSubscriptionCipher::class) throw new LogicException(); return new $type(); }
final class File{
    // Never read a real, mutable site overlay during preflight.
    public static function exists($path){ return false; }
}
require_once base_path().'/vendor/symfony/deprecation-contracts/function.php';
spl_autoload_register(static function(string $name) {
    foreach (['App\\'=>'app/', 'Symfony\\Component\\Yaml\\'=>'vendor/symfony/yaml/'] as $prefix=>$root) {
        if (strpos($name,$prefix)!==0) continue;
        $path=base_path().'/'.$root.str_replace('\\','/',substr($name,strlen($prefix))).'.php';
        if (is_file($path)) require_once $path;
    }
});
$input=json_decode(stream_get_contents(STDIN,4194305),true,20,JSON_THROW_ON_ERROR);
$config=[
  'fastcat.subscription.enabled'=>true,
  'fastcat.subscription.active_kid'=>$input['kid'],
  'fastcat.subscription.current.kid'=>$input['kid'],
  'fastcat.subscription.current.key'=>$input['key'],
  'v2board.app_name'=>'FastCat'
];
$ua=trim($input['agent']);
$client=(new Classifier())->classify($ua);
$client['user_agent']=$ua;
$servers=[];
$names=[];
foreach ($input['nodes'] as $node) {
    $match=null;
    // Both arrays arrive sorted by legacy priority then ID. Expansion occurs
    // after account/group authorization, in exactly one policy layer.
    foreach ($node['policies'] as $rule) {
        if (Policy::clientPolicyMatches((object)$rule,$client)) { $match=$rule; break; }
    }
    if (!Policy::clientVisibilityAllows($node['visibility'],$match!==null,$match['visibility']??null)) continue;
    $mode=($match['delivery_mode']??'')?:$node['mode'];
    $key='v2node:'.$node['id'];
    foreach ($node['entries'] as $entry) {
        if ($mode==='primary_only'&&!$entry['primary']) continue;
        $name=$node['name'].($mode==='primary_only'?'':'｜'.($entry['primary']?'主入口':$entry['name']));
        if (isset($names[$name])) throw new RuntimeException();
        $names[$name]=true;
        $servers[]=['type'=>'v2node','protocol'=>$node['protocol'],'name'=>$name,
          'id'=>$node['id'],'host'=>$entry['host'],'port'=>$entry['port'],
          'tls_settings'=>['server_name'=>$node['sni'],'fcn_trust_mode'=>$node['pin']===''?'ca':'spki','fcn_spki_sha256'=>$node['pin']],
          '_entry_mode'=>$mode,'_entry_logical_name'=>$node['name'],'_entry_logical_key'=>$key,
          '_entry_check_url'=>($match['check_url']??'')?:$node['check_url'],
          '_entry_check_interval'=>($match['check_interval']??0)?:$node['check_interval']];
    }
}
if (!$servers) {exit(3);}
$renderer=new FastCatV1($input['user'],FastCatV1::compatibleServers($servers,true));
echo $renderer->handle();
