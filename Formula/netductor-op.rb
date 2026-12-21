class NetductorOp < Formula
  desc "Netductor operator (Mac client) — netductor-op only"
  homepage "https://github.com/PavelNeyman/netductor"
  version "0.9.798"
  license "MIT"
  on_macos do
    on_arm do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.798/netductor-op-darwin-arm64"
      sha256 "916c50ce903138cd13803af7336a80c54870601bea563a0a99e9197cf4b9434a"
    end
    on_intel do
      url "https://github.com/PavelNeyman/netductor/releases/download/v0.9.798/netductor-op-darwin-amd64"
      sha256 "806182a1270945ca4e49d8268354299890183437747e7f4a50a1e0c354299d8c"
    end
  end
  def install
    bin.install Dir["netductor-op-*"].first => "netductor-op"
  end
  test do
    assert_match "operator", shell_output("#{bin}/netductor-op version 2>&1")
  end
end
