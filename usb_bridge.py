#!/usr/bin/env python3
import argparse
import binascii
import socket
import struct
import sys
import threading
import time
import serial

SYNC = b"\xA5\x5A"
MAGIC = 0xAE05
HDR_FMT = "<IHHB"
HDR_SIZE = 9
CRC_SIZE = 2
MAX_PAYLOAD = 1024
VALID_TYPES = {1, 2, 3, 4, 5, 6}


def crc16(data: bytes) -> int:
    return binascii.crc_hqx(data, 0xFFFF)


def main():
    parser = argparse.ArgumentParser(description="DeskAI USB-serial to UDP bridge (CRC-16)")
    parser.add_argument("--port", default="/dev/ttyUSB0")
    parser.add_argument("--baud", type=int, default=921600)
    parser.add_argument("--server", default="127.0.0.1:8000")
    parser.add_argument(
        "--tts-pace-ms",
        type=float,
        default=12.0,
        help="Min spacing between downlink TTS packets in ms (0 disables)",
    )
    args = parser.parse_args()

    host, port_s = args.server.rsplit(":", 1)
    target = (host, int(port_s))
    pace_s = max(0.0, args.tts_pace_ms / 1000.0)

    ser = serial.Serial()
    ser.port = args.port
    ser.baudrate = args.baud
    ser.bytesize = serial.EIGHTBITS
    ser.parity = serial.PARITY_NONE
    ser.stopbits = serial.STOPBITS_ONE
    ser.timeout = 0.02
    ser.dtr = False
    ser.rts = False
    ser.open()
    ser.reset_input_buffer()

    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.bind(("127.0.0.1", 0))
    sock.settimeout(0.5)

    write_lock = threading.Lock()
    stop = threading.Event()

    def udp_to_serial():
        rx_count = 0
        last_tts_ts = 0.0
        while not stop.is_set():
            try:
                data, _ = sock.recvfrom(2048)
            except socket.timeout:
                continue
            except OSError:
                break
            if len(data) < HDR_SIZE:
                continue

            _, _, length, msg_type = struct.unpack(HDR_FMT, data[:HDR_SIZE])
            if msg_type == 2 and pace_s > 0.0:
                now = time.monotonic()
                wait = pace_s - (now - last_tts_ts)
                if wait > 0:
                    time.sleep(wait)
                last_tts_ts = time.monotonic()

            frame = SYNC + data + struct.pack("<H", crc16(data))
            with write_lock:
                try:
                    ser.write(frame)
                except serial.SerialException as exc:
                    print(f"Serial write error: {exc}", file=sys.stderr)
                    stop.set()
                    break

            rx_count += 1
            if rx_count == 1 or rx_count % 25 == 0 or msg_type != 2:
                print(f"<- UDP reply #{rx_count} type={msg_type} len={length}")

    rx_thread = threading.Thread(target=udp_to_serial, daemon=True)
    rx_thread.start()
    print(
        f"Bridge active: {args.port}@{args.baud} <-> udp://{target[0]}:{target[1]} "
        f"(CRC-16, tts-pace={args.tts_pace_ms}ms)"
    )

    buf = bytearray()
    tx_count = 0
    bad_crc = 0
    seq_gaps = 0
    last_mic_seq = None

    try:
        while not stop.is_set():
            waiting = ser.in_waiting
            chunk = ser.read(min(waiting, 4096) if waiting else 1)
            if not chunk:
                continue
            buf.extend(chunk)
            while len(buf) >= 2 + HDR_SIZE + CRC_SIZE:
                idx = buf.find(SYNC)
                if idx == -1:
                    if buf[-1] == SYNC[0]:
                        buf[:] = buf[-1:]
                    else:
                        buf.clear()
                    break
                if idx > 0:
                    del buf[:idx]
                if len(buf) < 2 + HDR_SIZE + CRC_SIZE:
                    break

                seq, magic, length, msg_type = struct.unpack(HDR_FMT, bytes(buf[2 : 2 + HDR_SIZE]))
                if magic != MAGIC or length > MAX_PAYLOAD or msg_type not in VALID_TYPES:
                    del buf[:1]
                    continue

                total = 2 + HDR_SIZE + length + CRC_SIZE
                if len(buf) < total:
                    break

                pkt = bytes(buf[2 : 2 + HDR_SIZE + length])
                got_crc = struct.unpack("<H", bytes(buf[2 + HDR_SIZE + length : total]))[0]
                if crc16(pkt) != got_crc:
                    bad_crc += 1
                    print(f"! Uplink CRC fail #{bad_crc} (seq={seq} type={msg_type} len={length})")
                    del buf[:2]
                    continue

                del buf[:total]
                if msg_type == 1:
                    if last_mic_seq is not None and seq != last_mic_seq + 1 and seq > last_mic_seq:
                        seq_gaps += (seq - last_mic_seq - 1)
                        print(f"! Uplink seq gap: {last_mic_seq} -> {seq} (total missed={seq_gaps})")
                    last_mic_seq = seq

                sock.sendto(pkt, target)
                tx_count += 1
                if tx_count == 1 or tx_count % 50 == 0 or msg_type != 1 or length == 0:
                    print(
                        f"-> UDP seq={seq} type={msg_type} len={length} "
                        f"(bad_crc={bad_crc} gaps={seq_gaps})"
                    )
    except KeyboardInterrupt:
        pass
    finally:
        stop.set()
        sock.close()
        ser.close()


if __name__ == "__main__":
    main()
