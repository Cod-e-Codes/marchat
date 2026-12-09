class Marchat < Formula
  desc "Terminal chat with WebSockets, optional E2E encryption, and plugins"
  homepage "https://github.com/Cod-e-Codes/marchat"
  version "1.3.11"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.11/marchat-v1.3.11-darwin-arm64.zip"
      sha256 "e7c6eddd233d79f23b9342aa19e463b67cef86d016580eba2405e24dea99c79b"
    end
    on_intel do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.11/marchat-v1.3.11-darwin-amd64.zip"
      sha256 "c8543bbbcffacaaf0a10a8ce4a710d8f84b177bf1485a8e277f4edb21117b872"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.11/marchat-v1.3.11-linux-arm64.zip"
      sha256 "61344abeb490c98ec726011af7451256588533b59f4f0eb3eb09eff5812b692b"
    end
    on_intel do
      url "https://github.com/Cod-e-Codes/marchat/releases/download/v1.3.11/marchat-v1.3.11-linux-amd64.zip"
      sha256 "7875a81e9b13ba56016b84ae0c25c45e34ee60679b0c09c590d6133d8459dadc"
    end
  end

  def install
    if OS.mac?
      if Hardware::CPU.arm?
        bin.install "marchat-client-darwin-arm64" => "marchat-client"
        bin.install "marchat-server-darwin-arm64" => "marchat-server"
      else
        bin.install "marchat-client-darwin-amd64" => "marchat-client"
        bin.install "marchat-server-darwin-amd64" => "marchat-server"
      end
    elsif OS.linux?
      if Hardware::CPU.arm?
        bin.install "marchat-client-linux-arm64" => "marchat-client"
        bin.install "marchat-server-linux-arm64" => "marchat-server"
      else
        bin.install "marchat-client-linux-amd64" => "marchat-client"
        bin.install "marchat-server-linux-amd64" => "marchat-server"
      end
    end
  end

  test do
    ENV["MARCHAT_DOCTOR_NO_NETWORK"] = "1"
    system "#{bin}/marchat-client", "-doctor-json"
  end
end
