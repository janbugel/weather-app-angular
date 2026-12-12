// Optional second place to read benchmark data from. The scheduled GitHub
// Action publishes each run to the repository's `data` branch, so the hosted
// page stays current without being redeployed. Set to '' to use only the
// data file next to this page (what `weatherbench serve` writes).
window.WEATHERBENCH_DATA_URL = 'https://raw.githubusercontent.com/janbugel/weather-app-angular/data/benchmark.json';
