package com.redsecretsxai;

import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.util.*;

public class RunVectors {
    static int fails = 0;
    static void pass(String n) { System.out.println("PASS " + n); }
    static void fail(String n, String d) { System.out.println("FAIL " + n + " " + d); fails++; }
    static void fail(String n) { fail(n, ""); }
    static byte[] unhex(String h) {
        if (h == null || h.isEmpty()) return new byte[0];
        byte[] o = new byte[h.length() / 2];
        for (int i = 0; i < o.length; i++) o[i] = (byte) Integer.parseInt(h.substring(i * 2, i * 2 + 2), 16);
        return o;
    }
    static boolean eq(byte[] a, byte[] b) { return Arrays.equals(a, b); }
    static byte[] ptRule(int n) {
        byte[] o = new byte[n];
        for (int i = 0; i < n; i++) o[i] = (byte) ((i * 31 + 7) & 0xff);
        return o;
    }

    public static void main(String[] args) throws Exception {
        String root = System.getenv().getOrDefault("RSX_ROOT", Path.of("").toAbsolutePath().resolve("../..").normalize().toString());
        int ver = Rsx.abiVersion();
        System.out.println("abi " + ver);
        if (ver != 2) { fail("abi", "want 2"); System.exit(1); }

        String tmp = Files.createTempDirectory("rsx_java_vec_").toString();
        ProcessBuilder pb = new ProcessBuilder("python3", root + "/sdk/cpp/_emit_cases.py", root + "/vectors");
        pb.environment().put("RSX_VEC_TMP", tmp);
        pb.redirectError(ProcessBuilder.Redirect.INHERIT);
        Process proc = pb.start();
        BufferedReader br = new BufferedReader(new InputStreamReader(proc.getInputStream(), StandardCharsets.UTF_8));

        Rsx sess = null;
        byte[] aad = null;
        String line;
        while ((line = br.readLine()) != null) {
            String[] parts = line.split("\t", -1);
            String type = parts[0], name = parts.length > 1 ? parts[1] : "?";
            Map<String, String> f = new HashMap<>();
            for (int i = 2; i < parts.length; i++) {
                int eqp = parts[i].indexOf('=');
                if (eqp > 0) f.put(parts[i].substring(0, eqp), parts[i].substring(eqp + 1));
            }
            try {
                switch (type) {
                    case "sha256" -> {
                        if (eq(Rsx.sha256(unhex(f.get("msg"))), unhex(f.get("hash")))) pass(name); else fail(name);
                    }
                    case "hmac" -> {
                        if (eq(Rsx.hmac(unhex(f.get("key")), unhex(f.get("msg"))), unhex(f.get("mac")))) pass(name); else fail(name);
                    }
                    case "hkdf" -> {
                        int L = Integer.parseInt(f.get("L"));
                        if (eq(Rsx.hkdf(unhex(f.get("ikm")), unhex(f.get("salt")), unhex(f.get("info")), L), unhex(f.get("okm"))))
                            pass(name); else fail(name);
                    }
                    case "aead" -> {
                        var r = Rsx.aeadEncrypt(unhex(f.get("key")), unhex(f.get("nonce")), unhex(f.get("aad")), unhex(f.get("pt")));
                        if (eq(r.ct(), unhex(f.get("ct"))) && eq(r.tag(), unhex(f.get("tag")))) pass(name); else fail(name);
                    }
                    case "argon2" -> {
                        byte[] got = Rsx.argon2Ext(unhex(f.get("pw")), unhex(f.get("salt")), unhex(f.get("secret")),
                                unhex(f.get("ad")), Integer.parseInt(f.get("t")), Integer.parseInt(f.get("m")),
                                Integer.parseInt(f.get("p")), unhex(f.get("tag")).length);
                        if (eq(got, unhex(f.get("tag")))) pass(name); else fail(name);
                    }
                    case "rsx1" -> {
                        byte[] pw = f.get("password").getBytes(StandardCharsets.UTF_8);
                        byte[] blob = unhex(f.get("blob"));
                        if ("OK".equals(f.get("expect"))) {
                            if (eq(Rsx.open1Ok(pw, blob), unhex(f.get("pt")))) pass(name); else fail(name);
                        } else {
                            if (Rsx.open1Rc(pw, blob) != Rsx.OK) pass(name); else fail(name, "accepted");
                        }
                    }
                    case "rsx2" -> {
                        byte[] pw = f.get("password").getBytes(StandardCharsets.UTF_8);
                        byte[] sk = unhex(f.get("sk"));
                        byte[] blob = unhex(f.get("blob"));
                        if ("OK".equals(f.get("expect"))) {
                            if (eq(Rsx.open2Ok(pw, sk, blob), unhex(f.get("pt")))) pass(name); else fail(name);
                        } else {
                            if (Rsx.open2Rc(pw, sk, blob) != Rsx.OK) pass(name); else fail(name, "accepted");
                        }
                    }
                    case "rsx3_session" -> {
                        byte[] kxai = unhex(f.get("kxai"));
                        if (kxai.length != 87 || kxai[4] != 2) { fail(name, "bad kxai"); break; }
                        Path km = Path.of(tmp, "k.kxai");
                        Files.write(km, kxai);
                        aad = unhex(f.get("aad"));
                        sess = new Rsx(f.get("password").getBytes(StandardCharsets.UTF_8), km.toString());
                        pass(name);
                    }
                    case "rsx3" -> {
                        byte[] blob = Files.readAllBytes(Path.of(f.get("blob_path")));
                        if ("OK".equals(f.get("expect"))) {
                            int n = Integer.parseInt(f.get("pt_len"));
                            if (eq(sess.open3(aad, blob), ptRule(n))) pass(name); else fail(name);
                        } else {
                            try {
                                sess.open3(aad, blob);
                                fail(name, "accepted");
                            } catch (RuntimeException e) {
                                pass(name);
                            }
                        }
                    }
                    case "getmap_hook" -> {
                        Path decl = Path.of(tmp, "declined.kxai");
                        Files.deleteIfExists(decl);
                        Rsx g = Rsx.getMapSession(decl.toString(), "pw".getBytes(), () -> false);
                        if (g == null && !Files.exists(decl)) pass(name); else fail(name);
                    }
                    default -> fail(name, "unknown " + type);
                }
            } catch (Exception e) {
                fail(name, e.getMessage() == null ? e.toString() : e.getMessage());
            }
        }
        proc.waitFor();
        if (sess != null) {
            // binding regressions (real lib)
            try { sess.seal3(new byte[0], null); fail("regress/null_pt", "accepted"); } catch (NullPointerException e) { pass("regress/null_pt"); }
            byte[] bl = sess.seal3("a".getBytes(), "x".getBytes());
            byte[] tam = bl.clone(); tam[tam.length - 1] ^= 1;
            try { sess.open3("a".getBytes(), tam); fail("regress/auth_map", "accepted"); } catch (Rsx.AuthException e) { pass("regress/auth_map"); } catch (RuntimeException e) { fail("regress/auth_map", e.toString()); }
            try { sess.open3("a".getBytes(), "garbage-not-rsx".getBytes()); fail("regress/format_map", "accepted"); } catch (Rsx.FormatException e) { pass("regress/format_map"); } catch (RuntimeException e) { fail("regress/format_map", e.toString()); }
            sess.close();
            try { sess.close(); pass("regress/double_close"); } catch (Throwable e) { fail("regress/double_close", e.toString()); }
        }
        System.out.println(fails + " failures");
        System.exit(fails == 0 ? 0 : 1);
    }
}
