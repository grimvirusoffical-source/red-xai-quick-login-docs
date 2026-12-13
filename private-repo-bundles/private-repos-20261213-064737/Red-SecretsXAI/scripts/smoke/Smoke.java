import com.redxai.encrypt.*;
import java.nio.file.*;
public class Smoke {
  static void need(boolean c, String m) { if (!c) throw new AssertionError("FAIL " + m); }
  public static void main(String[] a) throws Exception {
    Path port = Paths.get(".red-xai-port").toAbsolutePath();
    Files.writeString(Path.of("notes.txt"), "secret notes");
    String out = RedSecret.encryptFile("notes.txt", "password", "port", port.toString(), () -> true, false);
    Files.delete(Path.of("notes.txt"));
    boolean wrong = false; try { RedSecret.decryptFile(out, "wrong"); } catch (WrongPasswordException e) { wrong = true; }
    need(wrong, "wrong password accepted");
    need(Files.readString(Path.of(RedSecret.decryptFile(out, "password", null, null, port.toString(), null, false))).equals("secret notes"), "file round-trip");
    need(RedSecret.decryptText(RedSecret.encryptText("hello", "password", "password", null, null), "password").equals("hello"), "text");
    boolean bad = false; try { SafeNames.safeOutputName("../x"); } catch (UnsafeFilenameException e) { bad = true; }
    need(bad, "unsafe name accepted");
    Files.createDirectories(Path.of("dir/sub")); Files.writeString(Path.of("dir/sub/a.txt"), "A"); Files.writeString(Path.of("dir/b.txt"), "B");
    RedSecret.encryptFolder("dir", "password", "dir.Red_SecretXAI", "port", port.toString(), () -> true, RedSecret.ARCH_COMPRESS, null, null);
    RedSecret.decryptFolder("dir.Red_SecretXAI", "password", "restored", port.toString(), null, 0, null, null);
    need(Files.readString(Path.of("restored/sub/a.txt")).equals("A") && Files.readString(Path.of("restored/b.txt")).equals("B"), "folder round-trip");
    need(RedSecret.hwTokenEx().token().length == 32 && !RedSecret.hwProviderName().isEmpty(), "hw token");
    // release regressions (bundled native loads from the jar: RSX_LIB is not set by smoke_all.sh)
    need(System.getenv("RSX_LIB") == null, "smoke must run without RSX_LIB");
    byte[] img = new byte[1 << 20]; new java.util.Random(1).nextBytes(img); Files.write(Path.of("disk.img"), img);
    RedSecret.encryptDrive("disk.img", "password", "disk.Red_SecretXAI", port.toString(), () -> true, RedSecret.ARCH_COMPRESS, null, null);
    RedSecret.decryptDrive("disk.Red_SecretXAI", "password", "disk-restored.img", port.toString(), null, 0, null, null, null);
    need(java.util.Arrays.equals(Files.readAllBytes(Path.of("disk-restored.img")), img), "drive round-trip");
    java.util.concurrent.atomic.AtomicBoolean stop = new java.util.concurrent.atomic.AtomicBoolean(true);
    boolean cancelled = false;
    try { RedSecret.encryptFolder("dir", "password", "dir-c.Red_SecretXAI", "port", port.toString(), () -> true, RedSecret.ARCH_COMPRESS, (d, t) -> {}, stop); }
    catch (RedXAIException e) { cancelled = e.getMessage().contains("Cancel"); }
    need(cancelled, "cancel flag stops the job");
    long[] seen = {0};
    RedSecret.encryptFolder("dir", "password", "dir-p.Red_SecretXAI", "port", port.toString(), () -> true, RedSecret.ARCH_COMPRESS, (d, t) -> seen[0]++, null);
    need(seen[0] > 0, "progress callback fires");
    byte[] dz = RedSecret.duressSeal(new String[]{"real", "decoy"}, new byte[][]{"R".getBytes(), "D".getBytes()}, 8, 0);
    need(new String(RedSecret.duressOpen("decoy", dz, 8)).equals("D") && new String(RedSecret.duressOpen("real", dz, 8)).equals("R"), "duress");
    Ratchet tx = new Ratchet(new byte[32], new byte[16]), rx = new Ratchet(new byte[32], new byte[16]);
    need(new String(rx.open(tx.seal("m1".getBytes()))).equals("m1"), "ratchet");
    tx.close(); tx.close(); rx.close();
    var pv = RedSecret.archivePreview("dir.Red_SecretXAI", "password", port.toString());
    need(pv.entries().stream().anyMatch(e -> e.path().endsWith("a.txt")) && pv.summary().files() >= 2, "preview");
    boolean po = false; try { RedSecret.toImage("a", "b"); } catch (RedXAIException e) { po = e.getMessage().contains("Python SDK only"); }
    need(po, "python-only error");
    System.out.println("JAVA_SMOKE_OK");
  }
}
