<?php
// Run only from the trusted FC-Board installation at the same freeze point
// as the dump. The application key stays there. Never print hosts to a tty.
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

if (PHP_SAPI !== 'cli' || stream_isatty(STDOUT) || !is_file('bootstrap/app.php')) {
    fwrite(STDERR, "Run from FC-Board and redirect to a protected file.\n");
    exit(2);
}
ini_set('display_errors','0');
try {
    require getcwd().'/vendor/autoload.php';
    $app=require getcwd().'/bootstrap/app.php';
    $app->make(Kernel::class)->bootstrap();
    $result=[];
    foreach (DB::table('v2_node_entry_pool')->orderBy('id')->get(['id','host_encrypted']) as $entry) {
        $host=Crypt::decryptString($entry->host_encrypted);
        if (!$host || isset($result[$entry->id])) throw new RuntimeException();
        $result[$entry->id]=$host;
    }
    fwrite(STDOUT,json_encode(['entry_hosts'=>(object)$result],JSON_THROW_ON_ERROR)."\n");
} catch (Throwable $e) {
    fwrite(STDERR,"Entry export failed. Verify the frozen table and local application configuration.\n");
    exit(1);
}
