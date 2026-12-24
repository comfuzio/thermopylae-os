# Trial: Frigate on an N100

This trial decides whether containers may use the graphics chip in v0.2.0. It takes about two hours of work, spread over at least three days. Recorded video stands in for the cameras. Use a test version (0.1.6.x) that has the graphics chip, on a router that nobody depends on.

**It passes only if all of these are true:**

| What | Limit |
|---|---|
| Routing speed with Frigate | At least 95 % of the speed without it |
| Ping under load with Frigate | At most 2 ms more than without it |
| Time | At least three days without a crash, and without the router restarting |
| Heat | The router never stops Frigate in normal use, in the place where the box will stand |
| The screen | A connected monitor still shows the console |

## 1. Make the video, on your PC

A real camera sends two streams: a large one to keep, and a small one for recognition. Take a recording of your own with people or cars in it, at least 10 minutes long, and make both with [ffmpeg](https://ffmpeg.org/):

```sh
ffmpeg -i recording.mp4 -an -vf scale=1920:1080 -r 15 -c:v libx264 -b:v 4M -g 30 main.mp4
ffmpeg -i recording.mp4 -an -vf scale=640:360 -r 5 -c:v libx264 -b:v 512k -g 10 sub.mp4
```

Don't put such a recording in an issue or a pull request: others may be in it.

## 2. Write Frigate's settings

Save this as `config.yml`. It has two cameras; `cam3` and `cam4` follow later. The model is the small one that comes with Frigate.

```yaml
mqtt:
  enabled: false
detectors:
  ov:
    type: openvino
    device: GPU
model:
  width: 300
  height: 300
  input_tensor: nhwc
  input_pixel_format: bgr
  path: /openvino-model/ssdlite_mobilenet_v2.xml
  labelmap_path: /openvino-model/coco_91cl_bkgr.txt
ffmpeg:
  hwaccel_args: preset-vaapi
objects:
  track: [person, car]
record:
  enabled: true
cameras:
  cam1: &camera
    ffmpeg:
      inputs:
        - path: /video/main.mp4
          input_args: -re -stream_loop -1 -fflags +genpts
          roles: [record]
        - path: /video/sub.mp4
          input_args: -re -stream_loop -1 -fflags +genpts
          roles: [detect]
    detect:
      enabled: true
      width: 640
      height: 360
      fps: 5
  cam2: *camera
```

## 3. Copy the files to the router

`NAME` is your user on the router, and `192.168.1.1` its address.

```sh
scp main.mp4 sub.mp4 config.yml NAME@192.168.1.1:
ssh NAME@192.168.1.1
D=/var/lib/containers/thermo/frigate
sudo mkdir -p $D/video $D/config $D/media
sudo mv main.mp4 sub.mp4 $D/video/
sudo mv config.yml $D/config/
```

## 4. Measure without Frigate first

Connect two PCs by cable: one in your network, one on the internet side of the router. Start `iperf3 -s` on the second one. On the first one, five times:

```sh
iperf3 -c ADDRESS -t 60        # up
iperf3 -c ADDRESS -t 60 -R     # down
```

While each runs, also measure the ping: `ping -c 50 ADDRESS`. Write down the middle value of the five speeds, and of the five average pings. Then start a log on the router, which goes on for the whole trial:

```sh
sudo systemd-run --unit=trial sh -c 'while sleep 60; do date -Is; thermo container; podman exec frigate curl -s http://127.0.0.1:5000/api/stats; echo; done >> /var/trial.log 2>&1'
```

## 5. Start Frigate

`sudo thermo show -secrets > router.json`, and add this. `apps` is the network for containers; if you have none, make it on the page **Containers** first. The file holds your passwords, so delete it afterwards.

```json
"containers": [
  {"name": "frigate", "image": "ghcr.io/blakeblackshear/frigate:0.18.4", "network": "apps",
   "address": "10.89.0.20", "ports": ["8971"], "from": ["lan"],
   "volumes": ["config:/config", "media:/media/frigate", "video:/video:ro"],
   "memory_mb": 3500, "shm_mb": 256, "cpus": 3, "graphics": true}
]
```

```sh
sudo thermo apply router.json && sudo thermo confirm
rm router.json
sudo thermo container                 # the graphics chip: normal, at most 450 MHz
sudo thermo container logs frigate    # the first password of "admin" is here
```

The first start downloads some gigabytes. Then open `https://10.89.0.20:8971`. The browser warns once, because Frigate made its own certificate. Port 5000 asks for no password, so leave it closed.

You should see both pictures moving, and people and cars recognised. If not, `sudo thermo container logs frigate` says why; "Bus error" means that `shm_mb` is too small.

## 6. Measure with Frigate

Repeat step 4 after one hour, and then once a day. To be sure of a difference, compare on the same day: `sudo systemctl stop thermo-container@frigate`, measure, `sudo systemctl start thermo-container@frigate`, wait 10 minutes, measure again.

- **Day 1:** two cameras.
- **From day 2:** four cameras. Add `cam3: *camera` and `cam4: *camera` to `config.yml`, then `sudo thermo container restart frigate`.

Write down once a day:

| What | Where |
|---|---|
| Routing speed, up and down; ping under load | Step 4 |
| Temperature, state and speed of the chip | `sudo thermo container` |
| Time per picture, pictures per second, skipped pictures | In Frigate under System metrics; in the log `inference_speed`, `camera_fps`, `skipped_fps` |
| Power | A meter at the wall socket |
| Memory | `sudo thermo container` |

## 7. Once: heat, guard and screen

1. **One hour of full load.** Watch `sudo thermo container` while it runs:

   ```sh
   for i in 1 2 3 4; do timeout 3600 sh -c 'while :; do :; done' & done; wait
   ```

   From 85 °C on, the chip must be slowed down. From 95 °C on, Frigate must be stopped, with an alert, while routing goes on.
2. **The guard, without waiting for heat.** This sets lower limits until the next restart of the router. Frigate must stop within some seconds, with an alert:

   ```sh
   printf 'module=i915\ndriver=i915\nmhz=450\nslow=30\nstop=35\n' | sudo tee /run/limits
   sudo mount --bind /run/limits /usr/share/thermopylae/graphics
   ```

   Then `sudo umount /usr/share/thermopylae/graphics`. Frigate must start again by itself after 5 minutes below 75 °C.
3. **The screen.** Connect a monitor and a keyboard. The console must be readable before Frigate starts for the first time and after it, and you must be able to log in.
4. **H.265.** Make `sub.mp4` again with `-c:v libx265`, restart Frigate, and look whether both pictures still move.

## 8. The end

```sh
sudo systemctl stop trial
grep -c "Graphics chip: normal" /var/trial.log      # minutes at normal speed
grep -o "Graphics chip: s[a-z]*" /var/trial.log | sort | uniq -c    # minutes slowed down or stopped
sudo journalctl -k | grep -i "i915.*\(hang\|reset\|error\)"  # must find nothing
```

Send us the numbers of steps 4, 6 and 7, and whether something stopped. Please look through the log before you share any part of it.

Then remove the container on the page **Containers**, and `sudo rm -r /var/lib/containers/thermo/frigate /var/trial.log`.

**Not part of this trial:** a program that hangs the graphics chip on purpose, and real cameras over the network.
