package com.fastcat.platform.osprobe;

import android.app.Instrumentation;
import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Bundle;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.Arrays;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

/** Runs under a separate Android UID. No access to app sessions or test credentials. */
public final class Probe extends Instrumentation {
    private final SecureRandom random = new SecureRandom();
    private String stage = "startup";
    private boolean expectVPN;

    @Override public void onCreate(Bundle arguments) {
        expectVPN = "up".equals(arguments.getString("state"));
        start();
    }

    @Override public void onStart() {
        Bundle report = new Bundle();
        try {
            Context ctx = getTargetContext();
            ConnectivityManager manager = ctx.getSystemService(ConnectivityManager.class);
            stage = "network";
            // getActiveNetwork() can return a VPN before the OS unblocks the
            // new instrumentation UID. Wait for network readiness once, before
            // the first packet. A failed DNS or echo is never retried.
            CountDownLatch ready = new CountDownLatch(1);
            ConnectivityManager.NetworkCallback callback =
                    new ConnectivityManager.NetworkCallback() {
                @Override public void onBlockedStatusChanged(Network network, boolean blocked) {
                    NetworkCapabilities caps = manager.getNetworkCapabilities(network);
                    if (!blocked && caps != null && network.equals(manager.getActiveNetwork())
                            && caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) == expectVPN) {
                        ready.countDown();
                    }
                }
            };
            manager.registerDefaultNetworkCallback(callback);
            try {
                if (!ready.await(10, TimeUnit.SECONDS)) throw new IllegalStateException("not ready");
            } finally {
                manager.unregisterNetworkCallback(callback);
            }
            boolean vpn = expectVPN;
            if (vpn) {
                for (boolean six : new boolean[] {false, true}) {
                    String ip = six ? "IPv6" : "IPv4";
                    stage = "DNS " + ip;
                    InetAddress peer = address(six);
                    byte[] request = new byte[256];
                    random.nextBytes(request);
                    stage = "TCP " + ip;
                    try (Socket socket = new Socket()) {
                        socket.connect(new InetSocketAddress(peer, 443), 7000);
                        socket.setSoTimeout(7000);
                        socket.getOutputStream().write(request);
                        byte[] reply = new byte[request.length];
                        new DataInputStream(socket.getInputStream()).readFully(reply);
                        if (!Arrays.equals(request, reply)) throw new AssertionError();
                    }
                    stage = "UDP " + ip;
                    // Different packets on one socket exercise datagram boundaries.
                    try (DatagramSocket socket = new DatagramSocket()) {
                        socket.connect(peer, 443);
                        for (int length : new int[] {47, 256, 133}) {
                            byte[] packet = new byte[length];
                            random.nextBytes(packet);
                            if (!Arrays.equals(packet, exchange(socket, packet))) {
                                throw new AssertionError();
                            }
                        }
                    }
                }
            }
            report.putString("fcp", vpn ? "PASS DNS A AAAA TCP4 UDP4 TCP6 UDP6" : "PASS no VPN");
            finish(-1, report);
        } catch (Throwable e) {
            report.putString("fcp", "FAIL " + stage + " " + e.getClass().getSimpleName()
                    + " " + String.valueOf(e.getMessage()));
            finish(0, report);
        }
    }

    private byte[] exchange(DatagramSocket socket, byte[] data) throws Exception {
        socket.setSoTimeout(7000);
        socket.send(new DatagramPacket(data, data.length));
        DatagramPacket reply = new DatagramPacket(new byte[512], 512);
        socket.receive(reply);
        return Arrays.copyOf(reply.getData(), reply.getLength());
    }

    private InetAddress address(boolean six) throws Exception {
        ByteArrayOutputStream buf = new ByteArrayOutputStream();
        DataOutputStream msg = new DataOutputStream(buf);
        int id = random.nextInt(65536);
        msg.writeShort(id);
        msg.writeShort(256);
        msg.writeShort(1);
        msg.write(new byte[6]);
        for (String label : new String[] {"probe", "fastcat", "invalid"}) {
            msg.writeByte(label.length());
            msg.write(label.getBytes(StandardCharsets.US_ASCII));
        }
        msg.writeByte(0);
        msg.writeShort(six ? 28 : 1);
        msg.writeShort(1);
        try (DatagramSocket socket = new DatagramSocket()) {
            socket.connect(InetAddress.getByName("100.69.0.2"), 53);
            byte[] reply = exchange(socket, buf.toByteArray());
            if (reply.length < 12 || (reply[0] & 255) != (id >> 8) ||
                    (reply[1] & 255) != (id & 255) || (reply[2] & 128) == 0 ||
                    (reply[3] & 15) != 0 || reply[7] != 1) throw new AssertionError();
            byte[] ip = Arrays.copyOfRange(reply, reply.length - (six ? 16 : 4), reply.length);
            InetAddress peer = InetAddress.getByAddress(ip);
            if (!peer.equals(InetAddress.getByName(six ? "fd52:fc:1::1" : "198.18.0.1"))) {
                throw new AssertionError();
            }
            return peer;
        }
    }
}
